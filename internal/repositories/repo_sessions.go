package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func escapeSQLiteLikePattern(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(s)
}

func (r *Repository) ForkSession(ctx context.Context, sourceSessionID, upToMessageID, customName string) (*domain.Session, error) {
	cutoff := strings.TrimSpace(upToMessageID)
	var fork domain.Session
	err := r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var source domain.Session
		if err := tx.Where("id = ? AND kind = ? AND deleted_at IS NULL", sourceSessionID, domain.SessionKindChat).Take(&source).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrNotFound
			}
			return err
		}
		history := tx.Model(&domain.Message{}).Where("session_id = ?", source.ID)
		contextEntries := tx.Where("scope_id = ?", source.ID)
		if cutoff != "" {
			var target domain.Message
			if err := tx.Select("seq").Where("session_id = ? AND id = ?", source.ID, cutoff).Take(&target).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return apperrors.ErrNotFound
				}
				return err
			}
			// Raw model steps use the user input's sequence until the reply is saved.
			// Exclude steps attached to a later reply and those of an unfinished turn.
			laterMessages := tx.Model(&domain.Message{}).Select("id").Where("session_id = ? AND seq > ?", source.ID, target.Seq)
			contextEntries = contextEntries.Where("message_seq <= ? AND COALESCE(source_message_id, '') NOT IN (?)", target.Seq, laterMessages).
				Where("(COALESCE(source_message_id, '') <> '' OR COALESCE(request_id, '') = '')")
			history = history.Where("seq <= ?", target.Seq)
		}

		name := strings.TrimSpace(customName)
		if name == "" {
			name = source.Name + " (Fork)"
		}
		fork = domain.Session{
			ID: uuid.NewString(), Kind: domain.SessionKindChat, Name: name, IsTitleLocked: true,
			WorkingDirectory: source.WorkingDirectory, ACPAgentID: source.ACPAgentID,
		}
		if err := tx.Create(&fork).Error; err != nil {
			return err
		}

		var messages []domain.Message
		if err := history.Session(&gorm.Session{}).Order("seq asc, id asc").Find(&messages).Error; err != nil {
			return err
		}
		messageIDs := make(map[string]string, len(messages))
		for i := range messages {
			message := &messages[i]
			id := uuid.NewString()
			messageIDs[message.ID] = id
			message.ID, message.SessionID = id, fork.ID
		}
		for i := range messages {
			message := &messages[i]
			if message.Role != "user" {
				continue
			}
			ref, body := domain.ParseReplyReference(message.Content)
			if ref == nil || messageIDs[ref.MessageID] == "" {
				continue
			}
			ref.MessageID = messageIDs[ref.MessageID]
			marker, err := domain.FormatReplyReferenceMarker(*ref)
			if err != nil {
				return err
			}
			message.Content = marker + "\n" + body
		}
		if len(messages) > 0 {
			if err := tx.CreateInBatches(&messages, 100).Error; err != nil {
				return err
			}
			// A subquery keeps long histories within SQLite's bound parameter limit.
			records := tx.Where("session_id = ? AND assistant_message_id IN (?)", source.ID, history.Select("id"))
			if err := copyForkReplyRecords(tx, records, fork.ID, messageIDs); err != nil {
				return err
			}
		}
		if err := copyForkContext(tx, contextEntries, source.ID, fork.ID, messageIDs, cutoff != ""); err != nil {
			return err
		}

		if cutoff == "" {
			var summaries []domain.SessionContextSummary
			if err := tx.Where("session_id = ?", source.ID).Find(&summaries).Error; err != nil {
				return err
			}
			for i := range summaries {
				summaries[i].ID, summaries[i].SessionID = uuid.NewString(), fork.ID
			}
			if len(summaries) > 0 {
				return tx.CreateInBatches(&summaries, 100).Error
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &fork, nil
}

func copyForkReplyRecords(tx, records *gorm.DB, forkID string, messageIDs map[string]string) error {
	var tools []domain.ToolCallRecord
	if err := records.Session(&gorm.Session{}).Find(&tools).Error; err != nil {
		return err
	}
	for i := range tools {
		record := &tools[i]
		id := messageIDs[*record.AssistantMessageID]
		record.ID, record.SessionID, record.AssistantMessageID = uuid.NewString(), forkID, &id
		if record.ToolName == "html_render" && strings.TrimSpace(record.MetadataJSON) != "" {
			record.MetadataJSON = remapHTMLRenderSessionMetadata(record.MetadataJSON, forkID)
		}
	}
	if len(tools) > 0 {
		if err := tx.CreateInBatches(&tools, 100).Error; err != nil {
			return err
		}
	}
	var thinking []domain.ThinkingRecord
	if err := records.Find(&thinking).Error; err != nil {
		return err
	}
	for i := range thinking {
		record := &thinking[i]
		id := messageIDs[*record.AssistantMessageID]
		record.ID, record.SessionID, record.AssistantMessageID = uuid.NewString(), forkID, &id
	}
	if len(thinking) > 0 {
		return tx.CreateInBatches(&thinking, 100).Error
	}
	return nil
}

func remapHTMLRenderSessionMetadata(raw, forkID string) string {
	var metadata map[string]any
	if err := json.Unmarshal([]byte(raw), &metadata); err != nil || metadata == nil {
		return raw
	}
	render, ok := metadata["htmlRender"].(map[string]any)
	if !ok || render == nil {
		return raw
	}
	render["sessionId"] = forkID
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return raw
	}
	return string(encoded)
}

func (r *Repository) ListSessionHTMLRenderIDs(ctx context.Context, sessionID string) ([]string, error) {
	var rows []struct {
		MetadataJSON string
	}
	if err := r.db.WithContext(ctx).
		Model(&domain.ToolCallRecord{}).
		Select("metadata_json").
		Where("session_id = ? AND tool_name = ?", sessionID, "html_render").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(rows))
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.MetadataJSON) == "" {
			continue
		}
		var metadata struct {
			HTMLRender struct {
				ID string `json:"id"`
			} `json:"htmlRender"`
		}
		if err := json.Unmarshal([]byte(row.MetadataJSON), &metadata); err != nil {
			continue
		}
		id := strings.TrimSpace(metadata.HTMLRender.ID)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, nil
}

func copyForkContext(tx, query *gorm.DB, sourceID, forkID string, messageIDs map[string]string, partial bool) error {
	var entries []domain.ContextEntry
	if err := query.Order("message_seq asc, id asc").Find(&entries).Error; err != nil {
		return err
	}
	sourceIDs := make([]int64, len(entries))
	var latestUserID int64
	for i := range entries {
		entry := &entries[i]
		if partial {
			switch entry.SourceKind {
			case "direct_user", "delegated_task", "human_input":
				latestUserID = entry.ID
			case "":
				if message, err := entry.Message(); err == nil && message.Role == "user" {
					latestUserID = entry.ID
				}
			}
		}
		sourceIDs[i], entry.ID, entry.ScopeID = entry.ID, 0, forkID
		if id, ok := messageIDs[entry.SourceMessageID]; ok {
			entry.SourceMessageID = id
		}
	}
	if len(entries) > 0 {
		if err := tx.CreateInBatches(&entries, 100).Error; err != nil {
			return err
		}
	}
	entryIDs := make(map[int64]int64, len(entries))
	for i, entry := range entries {
		entryIDs[sourceIDs[i]] = entry.ID
	}

	var checkpoints []domain.ContextCheckpoint
	if err := tx.Where("scope_id = ? AND active = ? AND status = ?", sourceID, true, "committed").Find(&checkpoints).Error; err != nil {
		return err
	}
	copied := checkpoints[:0]
	for _, checkpoint := range checkpoints {
		var ids []int64
		if err := json.Unmarshal([]byte(checkpoint.SourceIDs), &ids); err != nil {
			return err
		}
		// The checkpoint's coverage is stored as entry IDs, so a partial fork
		// can reuse its summary only when all covered entries were copied.
		// Keep the fork's newest input verbatim, as required by context projection.
		fits := len(ids) > 0
		for i, id := range ids {
			newID, ok := entryIDs[id]
			fits = fits && ok && id != latestUserID
			ids[i] = newID
		}
		if !fits {
			continue
		}
		encoded, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		checkpoint.ID, checkpoint.ScopeID = uuid.NewString(), forkID
		checkpoint.SourceIDs = string(encoded)
		checkpoint.ParentIDs = "[]" // Superseded parent checkpoints belong to the original scope.
		checkpoint.HistoryRevision, checkpoint.ProjectionRevision = 1, 1
		copied = append(copied, checkpoint)
	}
	if len(copied) > 0 {
		if err := tx.CreateInBatches(&copied, 100).Error; err != nil {
			return err
		}
	}

	var sourceHead domain.ContextHead
	err := tx.Where("scope_id = ?", sourceID).Take(&sourceHead).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	toolStubsJSON, err := remapForkToolStubs(sourceHead.ToolStubsJSON, entryIDs)
	if err != nil {
		return err
	}
	return tx.Create(&domain.ContextHead{
		ScopeID:            forkID,
		FrozenPrefixJSON:   sourceHead.FrozenPrefixJSON,
		PrefixMetaJSON:     sourceHead.PrefixMetaJSON,
		PinnedToolsJSON:    sourceHead.PinnedToolsJSON,
		ToolStubsJSON:      toolStubsJSON,
		LastToolsJSON:      sourceHead.LastToolsJSON,
		LastConfigID:       sourceHead.LastConfigID,
		LastModel:          sourceHead.LastModel,
		LastWindow:         sourceHead.LastWindow,
		LastOutputReserve:  sourceHead.LastOutputReserve,
		HistoryRevision:    1,
		ProjectionRevision: 1,
	}).Error
}

func remapForkToolStubs(raw string, entryIDs map[int64]int64) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	var sourceStubs map[int64]string
	if err := json.Unmarshal([]byte(trimmed), &sourceStubs); err != nil {
		return "", nil
	}
	remapped := make(map[int64]string, len(sourceStubs))
	for oldID, stub := range sourceStubs {
		if newID, ok := entryIDs[oldID]; ok && stub != "" {
			remapped[newID] = stub
		}
	}
	if len(remapped) == 0 {
		return "", nil
	}
	encoded, err := json.Marshal(remapped)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func (r *Repository) ListSessions(ctx context.Context, limit int, offset int, query string) ([]domain.Session, error) {
	var sessions []domain.Session
	q := r.dbWithContext(ctx).
		Where("kind = ? AND is_archived = ?", domain.SessionKindChat, false).
		Order("is_pinned desc, pinned_at desc, updated_at desc, id asc")
	if trimmed := strings.TrimSpace(query); trimmed != "" {
		like := "%" + escapeSQLiteLikePattern(trimmed) + "%"
		q = q.Where("name LIKE ? ESCAPE '\\'", like)
	}
	q = q.Limit(limit).Offset(offset)
	err := q.Find(&sessions).Error
	return sessions, err
}

func (r *Repository) ListArchivedSessions(ctx context.Context, limit int, offset int, query string) ([]domain.Session, error) {
	var sessions []domain.Session
	q := r.dbWithContext(ctx).
		Where("kind = ? AND is_archived = ?", domain.SessionKindChat, true).
		Order("archived_at desc, updated_at desc, id asc")
	if trimmed := strings.TrimSpace(query); trimmed != "" {
		like := "%" + escapeSQLiteLikePattern(trimmed) + "%"
		q = q.Where("name LIKE ? ESCAPE '\\'", like)
	}
	q = q.Limit(limit).Offset(offset)
	err := q.Find(&sessions).Error
	return sessions, err
}

func (r *Repository) SetSessionPinned(ctx context.Context, id string, pinned bool) error {
	var pinnedAt *time.Time
	if pinned {
		now := time.Now().UTC()
		pinnedAt = &now
	}
	result := r.dbWithContext(ctx).Model(&domain.Session{}).
		Where("id = ? AND kind = ? AND deleted_at IS NULL", id, domain.SessionKindChat).
		Where("is_pinned <> ?", pinned).
		UpdateColumns(map[string]any{"is_pinned": pinned, "pinned_at": pinnedAt})
	if result.Error != nil || result.RowsAffected > 0 {
		return result.Error
	}
	var count int64
	if err := r.dbWithContext(ctx).Model(&domain.Session{}).
		Where("id = ? AND kind = ? AND deleted_at IS NULL", id, domain.SessionKindChat).
		Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return apperrors.ErrNotFound
	}
	return nil
}

func (r *Repository) SetSessionArchived(ctx context.Context, id string, archived bool) error {
	var archivedAt *time.Time
	updates := map[string]any{"is_archived": archived, "archived_at": archivedAt}
	if archived {
		now := time.Now().UTC()
		archivedAt = &now
		updates["archived_at"] = archivedAt
		updates["is_pinned"] = false
		updates["pinned_at"] = nil
	}
	result := r.dbWithContext(ctx).Model(&domain.Session{}).
		Where("id = ? AND kind = ? AND deleted_at IS NULL", id, domain.SessionKindChat).
		Where("is_archived <> ?", archived).
		UpdateColumns(updates)
	if result.Error != nil || result.RowsAffected > 0 {
		return result.Error
	}
	var count int64
	if err := r.dbWithContext(ctx).Model(&domain.Session{}).
		Where("id = ? AND kind = ? AND deleted_at IS NULL", id, domain.SessionKindChat).
		Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return apperrors.ErrNotFound
	}
	return nil
}

func (r *Repository) ReadSessionExport(ctx context.Context, id string, includeTools, includeThinking bool) (domain.SessionExportSnapshot, error) {
	var snapshot domain.SessionExportSnapshot
	err := r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ? AND kind IN ? AND deleted_at IS NULL", id, []string{domain.SessionKindChat, domain.SessionKindACPDraft}).Take(&snapshot.Session).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrNotFound
			}
			return err
		}
		if err := tx.Where("session_id = ?", id).Order("created_at asc, seq asc, id asc").Find(&snapshot.Messages).Error; err != nil {
			return err
		}
		normalizeMessages(snapshot.Messages)
		if includeTools {
			if err := tx.Where("session_id = ? AND assistant_message_id IS NOT NULL", id).Order("started_at asc, id asc").Find(&snapshot.ToolCalls).Error; err != nil {
				return err
			}
		}
		if includeThinking {
			if err := tx.Where("session_id = ? AND assistant_message_id IS NOT NULL", id).Order("started_at asc, id asc").Find(&snapshot.Thinking).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return snapshot, err
}

func (r *Repository) GetSessionByID(ctx context.Context, id string) (*domain.Session, error) {
	var session domain.Session
	err := r.dbWithContext(ctx).First(&session, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("session %s: %w", id, apperrors.ErrNotFound)
	}
	return &session, err
}

func (r *Repository) CreateSession(ctx context.Context, name string, workingDirectory ...string) (*domain.Session, error) {
	session := &domain.Session{
		ID:   uuid.NewString(),
		Name: name,
	}
	if len(workingDirectory) > 0 {
		session.WorkingDirectory = workingDirectory[0]
	}
	err := r.dbWithContext(ctx).Create(session).Error
	return session, err
}

func (r *Repository) CreateACPDraftSession(ctx context.Context, workingDirectory string) (*domain.Session, error) {
	session := &domain.Session{
		ID:               uuid.NewString(),
		Kind:             domain.SessionKindACPDraft,
		Name:             "New Chat",
		WorkingDirectory: workingDirectory,
	}
	err := r.dbWithContext(ctx).Create(session).Error
	return session, err
}

func (r *Repository) PromoteACPDraftSession(ctx context.Context, id string) error {
	return r.dbWithContext(ctx).Model(&domain.Session{}).
		Where("id = ? AND kind = ? AND deleted_at IS NULL", id, domain.SessionKindACPDraft).
		UpdateColumns(map[string]any{"kind": domain.SessionKindChat, "updated_at": time.Now()}).
		Error
}

func (r *Repository) CreateSessionWithID(ctx context.Context, id, name string) (*domain.Session, error) {
	session := &domain.Session{
		ID:   id,
		Name: name,
	}
	err := r.dbWithContext(ctx).Create(session).Error
	return session, err
}

func (r *Repository) RenameSessionByUser(ctx context.Context, id, name string) error {
	return r.dbWithContext(ctx).Model(&domain.Session{}).
		Where("id = ?", id).
		Updates(map[string]any{"name": name, "is_title_locked": true, "updated_at": time.Now()}).
		Error
}

func (r *Repository) UpdateProvisionalSessionTitle(ctx context.Context, id, name string) (bool, error) {
	result := r.dbWithContext(ctx).Model(&domain.Session{}).
		Where("id = ? AND is_title_locked = ?", id, false).
		Updates(map[string]any{"name": name, "updated_at": time.Now()})
	return result.Error == nil && result.RowsAffected > 0, result.Error
}

func (r *Repository) UpdateSessionTitle(ctx context.Context, id, name string) (bool, error) {
	result := r.dbWithContext(ctx).Model(&domain.Session{}).
		Where("id = ? AND is_title_locked = ?", id, false).
		Updates(map[string]any{"name": name, "is_title_locked": true, "updated_at": time.Now()})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func (r *Repository) DeleteSession(ctx context.Context, id string) error {
	return r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var agents []domain.AgentDescriptor
		if err := tx.Where("root_id = ?", id).Find(&agents).Error; err != nil {
			return err
		}
		ids := []string{id}
		for _, a := range agents {
			ids = append(ids, a.SessionID)
		}
		for _, model := range []any{&domain.AgentDescriptor{}, &domain.AgentTurn{}, &domain.AgentTask{}, &domain.AgentArtifact{}, &domain.AgentApproval{}, &domain.AgentEvent{}} {
			if err := tx.Where("root_id = ?", id).Delete(model).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("target_id IN ?", ids).Delete(&domain.AgentInbox{}).Error; err != nil {
			return err
		}
		if err := tx.Where("session_id = ?", id).Delete(&domain.AgentRootRequest{}).Error; err != nil {
			return err
		}
		if err := tx.Where("session_id = ?", id).Delete(&domain.PlatformSession{}).Error; err != nil {
			return err
		}
		if err := tx.Where("session_id IN ?", ids).Delete(&domain.ThinkingRecord{}).Error; err != nil {
			return err
		}
		var teamRunIDs []string
		if err := tx.Model(&domain.TeamRun{}).Where("session_id IN ?", ids).Pluck("id", &teamRunIDs).Error; err != nil {
			return err
		}
		if len(teamRunIDs) > 0 {
			if err := tx.Where("team_run_id IN ?", teamRunIDs).Delete(&domain.TeamMemberRun{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("session_id IN ?", ids).Delete(&domain.TeamRun{}).Error; err != nil {
			return err
		}
		// Delete messages.
		if err := tx.Table("messages").Where("session_id IN ?", ids).Delete(nil).Error; err != nil {
			return err
		}
		// Delete tool call records.
		if err := tx.Table("tool_call_records").Where("session_id IN ?", ids).Delete(nil).Error; err != nil {
			return err
		}
		for _, model := range []any{&domain.ContextEntry{}, &domain.ContextCheckpoint{}, &domain.ContextHead{}} {
			if err := tx.Where("scope_id IN ?", ids).Delete(model).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("session_id IN ?", ids).Delete(&domain.SessionContextSummary{}).Error; err != nil {
			return err
		}
		// Delete the session row.
		return tx.Table("sessions").Where("id IN ?", ids).Delete(nil).Error
	})
}

// SearchChats scans SQL candidates in bounded batches so hidden timeline markers
// do not produce hits or change the pagination of visible results.
func (r *Repository) SearchChats(ctx context.Context, query, scope string, limit, offset int) ([]domain.ChatSearchHit, error) {
	return r.SearchChatsWithFilter(ctx, query, scope, "all", limit, offset)
}

func (r *Repository) SearchChatsWithFilter(ctx context.Context, query, scope, archivedFilter string, limit, offset int) ([]domain.ChatSearchHit, error) {
	like := "%" + escapeSQLiteLikePattern(query) + "%"
	includeTitles := scope != "messages" && scope != "code"
	includeMessages := scope != "titles"
	archivedClause := ""
	switch archivedFilter {
	case "active":
		archivedClause = " AND s.is_archived = 0"
	case "archived":
		archivedClause = " AND s.is_archived = 1"
	}
	sql := `SELECT s.id AS session_id, s.name AS session_name, s.working_directory, s.is_archived, '' AS message_id,
 '' AS role, s.name AS content, s.updated_at AS created_at, 0 AS seq, 0 AS kind
 FROM sessions s WHERE s.deleted_at IS NULL AND s.kind = 'chat'` + archivedClause + ` AND s.name LIKE ? ESCAPE '\' AND ? = 1
 UNION ALL
 SELECT s.id, s.name, s.working_directory, s.is_archived, m.id, m.role, m.content, m.created_at, m.seq, 1 AS kind
 FROM messages m JOIN sessions s ON s.id = m.session_id
 WHERE s.deleted_at IS NULL AND s.kind = 'chat'` + archivedClause + ` AND m.role IN ('user', 'assistant')
 AND m.content LIKE ? ESCAPE '\' AND ? = 1
 ORDER BY kind ASC, created_at DESC, session_id ASC, seq DESC, message_id ASC
 LIMIT ? OFFSET ?`
	titlesFlag := 0
	if includeTitles {
		titlesFlag = 1
	}
	messagesFlag := 0
	if includeMessages {
		messagesFlag = 1
	}
	lowerQuery := strings.ToLower(query)
	results := make([]domain.ChatSearchHit, 0, limit)
	skipped := 0
	for cursor := 0; ; cursor += 100 {
		var candidates []domain.ChatSearchHit
		if err := r.dbWithContext(ctx).Raw(sql, like, titlesFlag, like, messagesFlag, 100, cursor).Scan(&candidates).Error; err != nil {
			return nil, err
		}
		for _, hit := range candidates {
			if hit.MessageID != "" {
				hit.Content = domain.StripContentMarkers(hit.Content)
				if scope == "code" {
					codeMatch, ok := findMatchingCodeBlock(hit.Content, lowerQuery)
					if !ok {
						continue
					}
					hit.Content = codeMatch
				}
			}
			if !strings.Contains(strings.ToLower(hit.Content), lowerQuery) {
				continue
			}
			if skipped < offset {
				skipped++
				continue
			}
			results = append(results, hit)
			if len(results) == limit {
				return results, nil
			}
		}
		if len(candidates) < 100 {
			return results, nil
		}
	}
}

func findMatchingCodeBlock(content, lowerQuery string) (string, bool) {
	lines := strings.Split(content, "\n")
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0
	var block []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inFence {
			if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
				ch := trimmed[0]
				n := 0
				for n < len(trimmed) && trimmed[n] == ch {
					n++
				}
				if n >= 3 {
					inFence = true
					fenceChar = ch
					fenceLen = n
					block = block[:0]
					continue
				}
			}
			continue
		}
		if len(trimmed) >= fenceLen && trimmed[0] == fenceChar {
			n := 0
			for n < len(trimmed) && trimmed[n] == fenceChar {
				n++
			}
			if n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
				joined := strings.TrimSpace(strings.Join(block, "\n"))
				if strings.Contains(strings.ToLower(joined), lowerQuery) {
					return joined, true
				}
				inFence = false
				continue
			}
		}
		block = append(block, line)
	}
	if inFence {
		joined := strings.TrimSpace(strings.Join(block, "\n"))
		if strings.Contains(strings.ToLower(joined), lowerQuery) {
			return joined, true
		}
	}
	return "", false
}

// CreateTaskRunContext persists an isolated execution context for the chat engine.
// Its messages belong to run history and are excluded from ordinary chat listings/search.
func (r *Repository) CreateTaskRunContext(ctx context.Context, name, workingDirectory string) (*domain.Session, error) {
	session := &domain.Session{ID: uuid.NewString(), Name: name, Kind: domain.SessionKindTaskRun, IsTitleLocked: true, WorkingDirectory: workingDirectory}
	err := r.dbWithContext(ctx).Create(session).Error
	return session, err
}
