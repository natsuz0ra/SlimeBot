package repositories

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"

	"gorm.io/gorm"
)

const (
	sessionSearchSessionColumns = "s.id AS session_id, s.name, s.kind, s.working_directory, s.updated_at, s.created_at"
	sessionSearchMessageColumns = "id AS message_id, seq, role, created_at, content"
	sessionSearchContextLimit   = 400
	sessionSearchMatchLimit     = 600
)

func searchableSessionRows(db *gorm.DB) *gorm.DB {
	return db.Table("sessions s").Where("s.deleted_at IS NULL AND s.kind <> ?", domain.SessionKindSubagent)
}

func filteredSearchSessions(db *gorm.DB, filters domain.SessionSearchFilters, includeTaskRuns bool) *gorm.DB {
	query := searchableSessionRows(db)
	if filters.CurrentSessionID != "" {
		query = query.Where("s.id <> ?", filters.CurrentSessionID)
	}
	if len(filters.ExcludeSessionIDs) > 0 {
		query = query.Where("s.id NOT IN ?", filters.ExcludeSessionIDs[:min(20, len(filters.ExcludeSessionIDs))])
	}
	if filters.Since != nil {
		query = query.Where("julianday(s.updated_at) >= julianday(?)", filters.Since.UTC())
	}
	if filters.WorkingDirectory != "" {
		query = query.Where("s.working_directory LIKE ? ESCAPE '\\'", "%"+escapeSQLiteLikePattern(filters.WorkingDirectory)+"%")
	}
	if filters.IncludeTaskRuns != nil {
		includeTaskRuns = *filters.IncludeTaskRuns
	}
	if !includeTaskRuns {
		query = query.Where("s.kind = ?", domain.SessionKindChat)
	}
	return query
}

func sessionSearchMessageRows(db *gorm.DB, sessionID string) *gorm.DB {
	return db.Table("messages").Where("session_id = ? AND role IN ('user', 'assistant')", sessionID)
}

func sessionSearchLimit(value, fallback, maximum int) int {
	if value <= 0 {
		return fallback
	}
	return min(value, maximum)
}

func cleanSessionSearchText(content string) string {
	return strings.TrimSpace(domain.StripContentMarkers(content))
}

// sessionSearchExcerpt counts Unicode characters, including any ellipses.
// focus is a rune index in the original text.
func sessionSearchExcerpt(content string, focus, limit int) (string, bool) {
	if utf8.RuneCountInString(content) <= limit {
		return content, false
	}
	runes := []rune(content)
	start := min(max(0, focus-limit/2), len(runes)-limit+1)
	if start == 0 {
		return string(runes[:limit-1]) + "…", true
	}
	end := start + limit - 2
	if end == len(runes)-1 {
		return "…" + string(runes[start:]), true
	}
	return "…" + string(runes[start:end]) + "…", true
}

func trimSearchMessage(msg *domain.SessionSearchMessage, focus, limit int) {
	msg.Content, msg.Truncated = sessionSearchExcerpt(msg.Content, focus, limit)
}

func trimSearchSession(session *domain.SessionSearchSession) {
	session.Name, _ = sessionSearchExcerpt(cleanSessionSearchText(session.Name), 0, sessionSearchMatchLimit)
	session.WorkingDirectory, _ = sessionSearchExcerpt(session.WorkingDirectory, 0, 2048)
}

// firstSearchPreview returns the first visible nonempty message in the caller's order.
func firstSearchPreview(query *gorm.DB) (*domain.SessionSearchMessage, error) {
	rows, err := query.Select(sessionSearchMessageColumns).
		Where("is_stop_placeholder = ?", false).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var msg domain.SessionSearchMessage
		if err := rows.Scan(&msg.MessageID, &msg.Seq, &msg.Role, &msg.CreatedAt, &msg.Content); err != nil {
			return nil, err
		}
		msg.Content = cleanSessionSearchText(msg.Content)
		if msg.Content != "" {
			trimSearchMessage(&msg, 0, sessionSearchContextLimit)
			return &msg, nil
		}
	}
	return nil, rows.Err()
}

func (r *Repository) ListSearchableSessions(ctx context.Context, filters domain.SessionSearchFilters) (domain.SessionSearchPage[domain.SessionSearchSession], error) {
	limit := sessionSearchLimit(filters.Limit, 10, 20)
	page := domain.SessionSearchPage[domain.SessionSearchSession]{Items: make([]domain.SessionSearchSession, 0, limit)}
	err := r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := filteredSearchSessions(tx, filters, false).Count(&count).Error; err != nil {
			return err
		}
		page.Total = int(count)
		if err := filteredSearchSessions(tx, filters, false).
			Select(sessionSearchSessionColumns + `, (SELECT COUNT(*) FROM messages m
				WHERE m.session_id = s.id AND m.role IN ('user', 'assistant')) AS message_count`).
			Order("CASE WHEN s.kind = 'chat' THEN 0 ELSE 1 END, julianday(s.updated_at) DESC, s.id ASC").
			Limit(limit).Scan(&page.Items).Error; err != nil {
			return err
		}
		for i := range page.Items {
			session := &page.Items[i]
			trimSearchSession(session)
			preview, err := firstSearchPreview(sessionSearchMessageRows(tx, session.SessionID).
				Order("created_at DESC, seq DESC, id DESC"))
			if err != nil {
				return err
			}
			if preview != nil {
				session.Preview = preview.Content
			}
		}
		page.HasMore = len(page.Items) < page.Total
		return nil
	}, &sql.TxOptions{ReadOnly: true})
	return page, err
}

type sessionSearchQuery struct {
	terms  []string
	phrase string
}

func newSessionSearchQuery(query string) sessionSearchQuery {
	terms := strings.Fields(foldSessionSearchText(query))
	unique := make([]string, 0, len(terms))
	seen := make(map[string]struct{}, len(terms))
	for _, term := range terms {
		if _, exists := seen[term]; !exists {
			unique = append(unique, term)
			seen[term] = struct{}{}
		}
	}
	return sessionSearchQuery{terms: unique, phrase: strings.Join(terms, " ")}
}

// match reports term coverage, earliest match position and a phrase bonus.
// covered, when supplied, accumulates matches across one session.
func (q sessionSearchQuery) match(content string, covered []bool) (terms, focus, score int) {
	lower := foldSessionSearchText(content)
	first := len(lower)
	for i, term := range q.terms {
		if index := strings.Index(lower, term); index >= 0 {
			terms++
			first = min(first, index)
			if covered != nil {
				covered[i] = true
			}
		}
	}
	if terms == 0 {
		return 0, 0, 0
	}
	score = terms
	if terms == len(q.terms) {
		if index := strings.Index(lower, q.phrase); index >= 0 {
			first = index
			score += len(q.terms) + 1
		}
	}
	return terms, utf8.RuneCountInString(lower[:first]), score
}

type rankedSearchSession struct {
	domain.SessionSearchSession
	score int
}

func compareSearchSessions(a, b rankedSearchSession) int {
	switch {
	case a.Kind == domain.SessionKindChat && b.Kind != domain.SessionKindChat:
		return -1
	case b.Kind == domain.SessionKindChat && a.Kind != domain.SessionKindChat:
		return 1
	case a.score != b.score:
		return b.score - a.score
	case !a.UpdatedAt.Equal(b.UpdatedAt):
		return b.UpdatedAt.Compare(a.UpdatedAt)
	default:
		return strings.Compare(a.SessionID, b.SessionID)
	}
}

// SearchSessions scans one session at a time. Matching in Go supports Unicode
// lowercase comparisons across the title and visible messages.
func (r *Repository) SearchSessions(ctx context.Context, query string, filters domain.SessionSearchFilters) (domain.SessionSearchPage[domain.SessionSearchSession], error) {
	match := newSessionSearchQuery(query)
	limit := sessionSearchLimit(filters.Limit, 5, 20)
	page := domain.SessionSearchPage[domain.SessionSearchSession]{Items: make([]domain.SessionSearchSession, 0, limit)}
	if len(match.terms) == 0 {
		return page, nil
	}
	err := r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ranked, total, err := scanRankedSessions(tx, match, filters, limit)
		if err != nil {
			return err
		}
		for _, session := range ranked {
			page.Items = append(page.Items, session.SessionSearchSession)
		}
		page.Total, page.HasMore = total, len(page.Items) < total
		if len(page.Items) == 0 || page.Items[0].Match == nil {
			return nil
		}
		top := &page.Items[0]
		top.Context, err = searchMatchContext(tx, top.SessionID, top.Match)
		return err
	}, &sql.TxOptions{ReadOnly: true})
	return page, err
}

func scanRankedSessions(tx *gorm.DB, query sessionSearchQuery, filters domain.SessionSearchFilters, limit int) ([]rankedSearchSession, int, error) {
	rows, err := filteredSearchSessions(tx, filters, true).
		Select(sessionSearchSessionColumns + ", m.id, m.seq, m.role, m.created_at, m.content, m.is_stop_placeholder").
		Joins("LEFT JOIN messages m ON m.session_id = s.id AND m.role IN ('user', 'assistant')").
		Order("s.id ASC, m.seq ASC, m.id ASC").Rows()
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var current rankedSearchSession
	covered := make([]bool, len(query.terms))
	ranked := make([]rankedSearchSession, 0, limit+1)
	total := 0
	collect := func() {
		if current.SessionID == "" || slices.Contains(covered, false) {
			return
		}
		total++
		ranked = append(ranked, current)
		slices.SortFunc(ranked, compareSearchSessions)
		if len(ranked) > limit {
			ranked = ranked[:limit]
		}
	}
	for rows.Next() {
		var session domain.SessionSearchSession
		var directory, id, role, content sql.NullString
		var seq sql.NullInt64
		var created sql.NullTime
		var placeholder sql.NullBool
		if err := rows.Scan(&session.SessionID, &session.Name, &session.Kind, &directory,
			&session.UpdatedAt, &session.CreatedAt, &id, &seq, &role, &created, &content, &placeholder); err != nil {
			return nil, 0, err
		}
		if session.SessionID != current.SessionID {
			collect()
			clear(covered)
			session.WorkingDirectory = directory.String
			_, _, score := query.match(cleanSessionSearchText(session.Name), covered)
			trimSearchSession(&session)
			current = rankedSearchSession{SessionSearchSession: session, score: score}
			if score > 0 {
				current.MatchSource = "title"
			}
		}
		if !id.Valid {
			continue
		}
		current.MessageCount++
		if placeholder.Bool {
			continue
		}
		visible := cleanSessionSearchText(content.String)
		_, focus, score := query.match(visible, covered)
		if score > 0 && score >= current.score {
			msg := &domain.SessionSearchMessage{
				MessageID: id.String, Seq: seq.Int64, Role: role.String, CreatedAt: created.Time, Content: visible,
			}
			trimSearchMessage(msg, focus, sessionSearchMatchLimit)
			current.Match, current.MatchSource, current.score = msg, "message", score
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	collect()
	return ranked, total, nil
}

func searchMatchContext(tx *gorm.DB, sessionID string, anchor *domain.SessionSearchMessage) (*domain.SessionSearchMessage, error) {
	previous, err := firstSearchPreview(sessionSearchMessageRows(tx, sessionID).
		Where("(seq, id) < (?, ?)", anchor.Seq, anchor.MessageID).Order("seq DESC, id DESC"))
	if err != nil || previous != nil {
		return previous, err
	}
	return firstSearchPreview(sessionSearchMessageRows(tx, sessionID).
		Where("(seq, id) > (?, ?)", anchor.Seq, anchor.MessageID).Order("seq ASC, id ASC"))
}

// withSearchableSession keeps the visibility check and all follow-up reads in
// the same SQLite snapshot, even if the session is deleted concurrently.
func (r *Repository) withSearchableSession(ctx context.Context, sessionID string, read func(*gorm.DB) error) error {
	return r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := searchableSessionRows(tx).Where("s.id = ?", sessionID).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return apperrors.ErrNotFound
		}
		return read(tx)
	}, &sql.TxOptions{ReadOnly: true})
}

func (r *Repository) SearchSessionMessages(ctx context.Context, sessionID, query string, limit int) (domain.SessionSearchPage[domain.SessionSearchMessage], error) {
	match := newSessionSearchQuery(query)
	limit = sessionSearchLimit(limit, 5, 20)
	page := domain.SessionSearchPage[domain.SessionSearchMessage]{Items: make([]domain.SessionSearchMessage, 0, limit)}
	err := r.withSearchableSession(ctx, sessionID, func(tx *gorm.DB) error {
		if len(match.terms) == 0 {
			return nil
		}
		rows, err := sessionSearchMessageRows(tx, sessionID).Select(sessionSearchMessageColumns).
			Where("is_stop_placeholder = ?", false).Order("seq DESC, id DESC").Rows()
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var msg domain.SessionSearchMessage
			if err := rows.Scan(&msg.MessageID, &msg.Seq, &msg.Role, &msg.CreatedAt, &msg.Content); err != nil {
				return err
			}
			msg.Content = cleanSessionSearchText(msg.Content)
			terms, focus, _ := match.match(msg.Content, nil)
			if terms != len(match.terms) {
				continue
			}
			page.Total++
			if len(page.Items) < limit {
				trimSearchMessage(&msg, focus, sessionSearchMatchLimit)
				page.Items = append(page.Items, msg)
			}
		}
		page.HasMore = len(page.Items) < page.Total
		return rows.Err()
	})
	return page, err
}

func (r *Repository) ReadSessionMessages(ctx context.Context, sessionID string, offset, limit int, tail bool) (domain.SessionSearchPage[domain.SessionSearchMessage], error) {
	offset = max(offset, 0)
	limit = sessionSearchLimit(limit, 20, 50)
	page := domain.SessionSearchPage[domain.SessionSearchMessage]{Items: make([]domain.SessionSearchMessage, 0, limit)}
	err := r.withSearchableSession(ctx, sessionID, func(tx *gorm.DB) error {
		var count int64
		if err := sessionSearchMessageRows(tx, sessionID).Count(&count).Error; err != nil {
			return err
		}
		page.Total = int(count)
		order := "seq ASC, id ASC"
		if tail {
			order = "seq DESC, id DESC"
		}
		if err := sessionSearchMessageRows(tx, sessionID).Select(sessionSearchMessageColumns).
			Order(order).Offset(offset).Limit(limit).Scan(&page.Items).Error; err != nil {
			return err
		}
		if tail {
			slices.Reverse(page.Items)
		}
		for i := range page.Items {
			msg := &page.Items[i]
			msg.Content = cleanSessionSearchText(msg.Content)
			trimSearchMessage(msg, 0, 2000)
		}
		page.HasMore = len(page.Items) < page.Total-offset
		return nil
	})
	return page, err
}

func (r *Repository) ScrollSessionMessages(ctx context.Context, sessionID, messageID string, seq int64, window int) (domain.SessionSearchPage[domain.SessionSearchMessage], error) {
	window = sessionSearchLimit(window, 3, 10)
	page := domain.SessionSearchPage[domain.SessionSearchMessage]{Items: make([]domain.SessionSearchMessage, 0, 2*window+1)}
	err := r.withSearchableSession(ctx, sessionID, func(tx *gorm.DB) error {
		anchorQuery := sessionSearchMessageRows(tx, sessionID).Select(sessionSearchMessageColumns)
		if messageID != "" {
			anchorQuery = anchorQuery.Where("id = ?", messageID)
		} else {
			anchorQuery = anchorQuery.Where("seq = ?", seq)
		}
		var anchor domain.SessionSearchMessage
		if err := anchorQuery.Order("id ASC").Take(&anchor).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrNotFound
			}
			return err
		}
		if err := sessionSearchMessageRows(tx, sessionID).Select(sessionSearchMessageColumns).
			Where("(seq, id) < (?, ?)", anchor.Seq, anchor.MessageID).
			Order("seq DESC, id DESC").Limit(window).Scan(&page.Items).Error; err != nil {
			return err
		}
		slices.Reverse(page.Items)
		anchor.Anchor = true
		page.Items = append(page.Items, anchor)
		var after []domain.SessionSearchMessage
		if err := sessionSearchMessageRows(tx, sessionID).Select(sessionSearchMessageColumns).
			Where("(seq, id) > (?, ?)", anchor.Seq, anchor.MessageID).
			Order("seq ASC, id ASC").Limit(window).Scan(&after).Error; err != nil {
			return err
		}
		page.Items = append(page.Items, after...)
		for i := range page.Items {
			msg := &page.Items[i]
			msg.Content = cleanSessionSearchText(msg.Content)
			limit := 1500
			if msg.Anchor {
				limit = 4000
			}
			trimSearchMessage(msg, 0, limit)
		}
		var count int64
		if err := sessionSearchMessageRows(tx, sessionID).Count(&count).Error; err != nil {
			return err
		}
		page.Total, page.HasMore = int(count), len(page.Items) < int(count)
		return nil
	})
	return page, err
}

// FindSessionContent searches visible message text in chronological order.
func (r *Repository) FindSessionContent(ctx context.Context, sessionID, query string) (domain.SessionContentSearch, error) {
	page := domain.SessionContentSearch{Matches: []domain.SessionContentMatch{}}
	needle := foldSessionSearchText(strings.TrimSpace(query))
	err := r.withSearchableSession(ctx, sessionID, func(tx *gorm.DB) error {
		if needle == "" {
			return nil
		}
		rows, err := sessionSearchMessageRows(tx, sessionID).Select(sessionSearchMessageColumns).
			Where("is_stop_placeholder = ?", false).Order("seq ASC, id ASC").Rows()
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var hit domain.SessionContentMatch
			var content string
			if err := rows.Scan(&hit.MessageID, &hit.Seq, &hit.Role, &hit.CreatedAt, &content); err != nil {
				return err
			}
			content = cleanSessionSearchText(content)
			folded := foldSessionSearchText(content)
			first := strings.Index(folded, needle)
			if first < 0 {
				continue
			}
			hit.MatchCount = strings.Count(folded, needle)
			hit.Snippet, _ = sessionSearchExcerpt(content, utf8.RuneCountInString(folded[:first]), sessionSearchContextLimit)
			page.Matches = append(page.Matches, hit)
			page.Total += hit.MatchCount
		}
		return rows.Err()
	})
	return page, err
}

func foldSessionSearchText(content string) string {
	return strings.ToLower(content)
}
