package controller

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/logging"
	sbruntime "slimebot/internal/runtime"
	workspaceruntime "slimebot/internal/runtime/workspace"
	chatsvc "slimebot/internal/services/chat"
	sessionsvc "slimebot/internal/services/session"
	"strconv"
	"strings"
	"time"
)

type sessionMessagesResponse struct {
	Session                         *domain.Session                         `json:"session,omitempty"`
	CompactedUntilSeq               int64                                   `json:"compactedUntilSeq"`
	Messages                        []domain.Message                        `json:"messages"`
	ToolCallsByAssistantMessageID   map[string][]sessionsvc.ToolCallHistory `json:"toolCallsByAssistantMessageId"`
	ThinkingByAssistantMessageID    map[string][]sessionsvc.ThinkingHistory `json:"thinkingByAssistantMessageId"`
	ReplyTimingByAssistantMessageID map[string]sessionsvc.ReplyTiming       `json:"replyTimingByAssistantMessageId"`
	TeamRuns                        []domain.TeamRun                        `json:"teamRuns"`
	TeamMemberRuns                  []domain.TeamMemberRun                  `json:"teamMemberRuns"`
	HasMore                         bool                                    `json:"hasMore"`
}

func parseSessionMessagesCursor(raw string) (*time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, true
	}
	parsed, err := time.Parse(time.RFC3339Nano, trimmed)
	if err != nil {
		return nil, false
	}
	return &parsed, true
}

type listSessionsResponse struct {
	Sessions []domain.Session `json:"sessions"`
	HasMore  bool             `json:"hasMore"`
}

// ListSessions returns the current user's sessions.
func (h *HTTPController) ListSessions(c WebContext) {
	limit := 100
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			jsonError(c, http.StatusBadRequest, "limit must be a positive integer.")
			return
		}
		if parsed > 500 {
			parsed = 500
		}
		limit = parsed
	}
	offset := 0
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			jsonError(c, http.StatusBadRequest, "offset must be a non-negative integer.")
			return
		}
		offset = parsed
	}
	q := strings.TrimSpace(c.Query("q"))
	archived := strings.EqualFold(strings.TrimSpace(c.Query("archived")), "true")
	var (
		result sessionsvc.ListResult
		err    error
	)
	if archived {
		if lister, ok := h.sessions.(interface {
			ListArchived(ctx context.Context, limit, offset int, query string) (sessionsvc.ListResult, error)
		}); ok {
			result, err = lister.ListArchived(c.Request().Context(), limit, offset, q)
		} else {
			result = sessionsvc.ListResult{Sessions: []domain.Session{}}
		}
	} else {
		result, err = h.sessions.List(c.Request().Context(), limit, offset, q)
	}
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, listSessionsResponse{Sessions: result.Sessions, HasMore: result.HasMore})
}

// CreateSession creates a session; default name is used when name is omitted.
func (h *HTTPController) CreateSession(c WebContext) {
	var req struct {
		Name             string `json:"name"`
		WorkingDirectory string `json:"workingDirectory"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		jsonError(c, http.StatusBadRequest, "Invalid request payload format.")
		return
	}
	session, err := h.sessions.Create(c.Request().Context(), req.Name, req.WorkingDirectory)
	if err != nil {
		if errors.Is(err, sessionsvc.ErrInvalidWorkingDirectory) {
			jsonError(c, http.StatusBadRequest, err.Error())
			return
		}
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, session)
}

func (h *HTTPController) ForkSession(c WebContext) {
	var req struct {
		UpToMessageID string `json:"upToMessageId"`
		Name          string `json:"name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		jsonError(c, http.StatusBadRequest, "Invalid request payload format.")
		return
	}
	ctx, sourceID := c.Request().Context(), c.Param("id")
	session, err := h.sessions.Fork(ctx, sourceID, req.UpToMessageID, req.Name)
	if errors.Is(err, apperrors.ErrNotFound) {
		jsonError(c, http.StatusNotFound, "Session or message not found.")
		return
	}
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	cleanupFork := func(copyErr error) {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if cleanupErr := h.sessions.Delete(cleanup, session.ID); cleanupErr != nil {
			logging.Warn("fork_session_cleanup_failed", "session", session.ID, "err", cleanupErr)
		} else {
			if h.chatUploads != nil {
				if cleanupErr := h.chatUploads.PurgeSession(session.ID); cleanupErr != nil {
					logging.Warn("fork_attachment_cleanup_failed", "session", session.ID, "err", cleanupErr)
				}
			}
			if h.htmlRenders != nil {
				if cleanupErr := h.htmlRenders.PurgeSession(session.ID); cleanupErr != nil {
					logging.Warn("fork_html_render_cleanup_failed", "session", session.ID, "err", cleanupErr)
				}
			}
		}
		jsonInternalError(c, copyErr)
	}
	if h.chatUploads != nil {
		attachments, err := h.sessions.ListSessionAttachments(ctx, session.ID)
		if err == nil {
			err = h.chatUploads.CopyRetainedAttachments(ctx, sourceID, session.ID, attachments)
		}
		if err != nil {
			cleanupFork(err)
			return
		}
	}
	if h.htmlRenders != nil {
		renderIDs, err := h.sessions.ListSessionHTMLRenderIDs(ctx, session.ID)
		if err == nil {
			err = h.htmlRenders.CopySessionRenders(ctx, sourceID, session.ID, renderIDs)
		}
		if err != nil {
			cleanupFork(err)
			return
		}
	}
	c.JSON(http.StatusOK, session)
}

func (h *HTTPController) ValidateWorkingDirectory(c WebContext) {
	var req struct {
		Path string `json:"path"`
	}
	if !bindJSONOrBadRequest(c, &req, "path is required") {
		return
	}
	path, err := sessionsvc.ValidateWorkingDirectory(req.Path)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			workspaceResult(c, nil, err)
		} else {
			jsonError(c, http.StatusBadRequest, err.Error())
		}
		return
	}
	c.JSON(http.StatusOK, map[string]string{"path": path, "branch": sessionsvc.WorkingDirectoryGitBranch(path)})
}

func (h *HTTPController) BrowseWorkingDirectory(c WebContext) {
	listing, err := sessionsvc.BrowseWorkingDirectory(c.Query("path"))
	if err != nil {
		if errors.Is(err, sessionsvc.ErrInvalidWorkingDirectory) {
			jsonError(c, http.StatusBadRequest, err.Error())
			return
		}
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, listing)
}

// RenameSession renames a session.
func (h *HTTPController) RenameSession(c WebContext) {
	id := c.Param("id")
	var req struct {
		Name string `json:"name" binding:"required"`
	}
	if !bindJSONOrBadRequest(c, &req, "name is required.") {
		return
	}
	if err := h.sessions.RenameByUser(c.Request().Context(), id, req.Name); err != nil {
		jsonInternalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// SetBrowserSessionDiscard wires disposal of a deleted session's desktop page.
func (h *HTTPController) SetBrowserSessionDiscard(discard func(string) error) {
	h.browserSessionDiscard = discard
}

func (h *HTTPController) SetTurnLearningCleanup(forget func(string)) {
	h.forgetTurnLearning = forget
}

// DeleteSession deletes a session and related rows.
func (h *HTTPController) DeleteSession(c WebContext) {
	id := c.Param("id")
	ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
	defer cancel()
	if h.cooperative != nil {
		if err := h.cooperative.DrainRoot(ctx, id); err != nil {
			jsonError(c, http.StatusConflict, err.Error())
			return
		}
	}
	if h.checkpoints != nil {
		release, err := h.checkpoints.ReserveSessionMaintenance(id)
		if err != nil {
			fileCheckpointError(c, err)
			return
		}
		defer release()
		if err := h.checkpoints.CheckDeleteFileCheckpoints(id); err != nil {
			fileCheckpointError(c, err)
			return
		}
		h.checkpoints.CancelBackground(id)
	}
	relatedSessions := []string{id}
	if h.cooperative != nil {
		as, err := h.cooperative.Store.ListAgentArtifacts(ctx, id)
		if err != nil {
			jsonInternalError(c, err)
			return
		}
		manager := workspaceruntime.New(filepath.Join(sbruntime.SlimeBotHomeDir(), "agent-worktrees"))
		for i := range as {
			if err = manager.Archive(ctx, &as[i]); err != nil {
				jsonError(c, http.StatusConflict, err.Error())
				return
			}
		}
		if h.privacy != nil || h.browserSessionDiscard != nil || h.htmlRenders != nil {
			agents, err := h.cooperative.Store.ListAgents(ctx, id)
			if err != nil {
				jsonInternalError(c, err)
				return
			}
			for _, agent := range agents {
				relatedSessions = append(relatedSessions, agent.SessionID)
			}
		}
	}
	if h.privacy != nil {
		for _, sessionID := range relatedSessions {
			if err := h.privacy.DestroySession(sessionID); err != nil {
				jsonInternalError(c, err)
				return
			}
		}
	}
	if err := h.sessions.Delete(ctx, id); err != nil {
		jsonInternalError(c, err)
		return
	}
	if h.forgetTurnLearning != nil {
		h.forgetTurnLearning(id)
	}
	if h.browserSessionDiscard != nil {
		for _, sessionID := range relatedSessions {
			if err := h.browserSessionDiscard(sessionID); err != nil {
				logging.Warn("session_browser_cleanup_failed", "session", sessionID, "err", err)
			}
		}
	}
	if h.privacy != nil {
		// Invalidate auxiliary requests that may have started before the DB commit.
		for _, sessionID := range relatedSessions {
			if err := h.privacy.DestroySession(sessionID); err != nil {
				logging.Warn("session_privacy_cleanup_failed", "session", sessionID, "err", err)
			}
		}
	}
	if h.checkpoints != nil {
		if err := h.checkpoints.DeleteFileCheckpoints(id); err != nil {
			logging.Warn("session_file_checkpoint_cleanup_failed", "session", id, "err", err)
		}
	}
	if h.chatUploads != nil {
		if err := h.chatUploads.PurgeSession(id); err != nil {
			logging.Warn("session_attachment_cleanup_failed", "session", id, "err", err)
		}
	}
	if h.htmlRenders != nil {
		for _, sessionID := range relatedSessions {
			if err := h.htmlRenders.PurgeSession(sessionID); err != nil {
				logging.Warn("session_html_render_cleanup_failed", "session", sessionID, "err", err)
			}
		}
	}
	c.Status(http.StatusNoContent)
}

func (h *HTTPController) GetToolCallOutput(c WebContext) {
	output, err := h.sessions.GetToolCallOutput(c.Request().Context(), c.Param("id"), c.Param("messageId"), c.Param("toolCallId"))
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, map[string]string{"output": output})
}

// ListMessages returns session messages plus tool-call history keyed by assistant message id.
func (h *HTTPController) ListMessages(c WebContext) {
	var session *domain.Session
	if c.Query("includeSession") == "true" {
		var err error
		session, err = h.sessions.Get(c.Request().Context(), c.Param("id"))
		if err != nil {
			jsonInternalError(c, err)
			return
		}
	}
	h.listSessionMessages(c, c.Param("id"), 10, session, sessionsvc.HistoryOptions{CompactTools: c.Query("compactTools") == "true"})
}

func (h *HTTPController) RollbackSessionMessage(c WebContext) {
	sessionID := strings.TrimSpace(c.Param("id"))
	messageID := strings.TrimSpace(c.Param("messageId"))
	if sessionID == "" || messageID == "" {
		jsonError(c, http.StatusBadRequest, "Session ID and message ID are required.")
		return
	}
	if constants.IsMessagePlatformSessionID(sessionID) {
		jsonError(c, http.StatusBadRequest, "Message platform sessions cannot be rolled back.")
		return
	}
	// Hold the same reservation used by chat turns until both histories are invalidated.
	if h.checkpoints != nil {
		release, err := h.checkpoints.ReserveSessionMaintenance(sessionID)
		if err != nil {
			if errors.Is(err, workspaceruntime.ErrCheckpointBusy) {
				jsonError(c, http.StatusConflict, "A turn is running for this session.")
			} else {
				jsonInternalError(c, err)
			}
			return
		}
		defer release()
	}
	msg, err := h.sessions.RollbackFromUserMessage(c.Request().Context(), sessionID, messageID)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	if h.acpClient != nil {
		h.acpClient.ForgetSession(sessionID)
	}
	h.sweepSessionAttachments(c.Request().Context(), sessionID)
	if h.publishSessionSync != nil {
		h.publishSessionSync(sessionID, "rollback")
	}
	c.JSON(http.StatusOK, struct {
		MessageID string `json:"messageId"`
		Content   string `json:"content"`
		Seq       int64  `json:"seq"`
	}{MessageID: msg.ID, Content: msg.Content, Seq: msg.Seq})
}

func (h *HTTPController) listSessionMessages(c WebContext, sessionID string, defaultLimit int, session *domain.Session, opts sessionsvc.HistoryOptions) {
	listStart := time.Now()
	limit := defaultLimit
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		parsedLimit, err := strconv.Atoi(rawLimit)
		if err != nil || parsedLimit <= 0 {
			jsonError(c, http.StatusBadRequest, "limit must be a positive integer.")
			return
		}
		if parsedLimit > 50 {
			parsedLimit = 50
		}
		limit = parsedLimit
	}
	before, ok := parseSessionMessagesCursor(c.Query("before"))
	if !ok {
		jsonError(c, http.StatusBadRequest, "before must be RFC3339 format.")
		return
	}
	after, ok := parseSessionMessagesCursor(c.Query("after"))
	if !ok {
		jsonError(c, http.StatusBadRequest, "after must be RFC3339 format.")
		return
	}
	if before != nil && after != nil {
		jsonError(c, http.StatusBadRequest, "before and after cannot be used together.")
		return
	}

	var beforeSeq *int64
	if raw := strings.TrimSpace(c.Query("beforeSeq")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			jsonError(c, http.StatusBadRequest, "beforeSeq must be an integer.")
			return
		}
		beforeSeq = &v
	}
	var afterSeq *int64
	if raw := strings.TrimSpace(c.Query("afterSeq")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			jsonError(c, http.StatusBadRequest, "afterSeq must be an integer.")
			return
		}
		afterSeq = &v
	}
	if before != nil && beforeSeq == nil {
		jsonError(c, http.StatusBadRequest, "beforeSeq is required when before is set.")
		return
	}
	if after != nil && afterSeq == nil {
		jsonError(c, http.StatusBadRequest, "afterSeq is required when after is set.")
		return
	}

	history, err := h.sessions.GetMessageHistory(c.Request().Context(), sessionID, limit, before, beforeSeq, after, afterSeq, opts)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	if h.chatUploads != nil {
		for i := range history.Messages {
			for j := range history.Messages[i].Attachments {
				att := &history.Messages[i].Attachments[j]
				if att.Path == "" && att.ContentHash != "" {
					att.Path = h.chatUploads.PersistedPath(sessionID, att.ContentHash, att.Name)
				}
			}
		}
	}
	c.JSON(http.StatusOK, sessionMessagesResponse{
		Session:                         session,
		CompactedUntilSeq:               history.CompactedUntilSeq,
		Messages:                        history.Messages,
		ToolCallsByAssistantMessageID:   history.ToolCallsByAssistantMessageID,
		ThinkingByAssistantMessageID:    history.ThinkingByAssistantMessageID,
		ReplyTimingByAssistantMessageID: history.ReplyTimingByAssistantMessageID,
		TeamRuns:                        history.TeamRuns,
		TeamMemberRuns:                  history.TeamMemberRuns,
		HasMore:                         history.HasMore,
	})
	logging.Span("http_list_messages", listStart)
}

func (h *HTTPController) ListHistoryNav(c WebContext) {
	items, err := h.sessions.GetHistoryNav(c.Request().Context(), c.Param("id"))
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, map[string]any{"items": items})
}

func (h *HTTPController) GetContextUsage(c WebContext) {
	sessionID := c.Param("id")
	modelID := strings.TrimSpace(c.Query("modelId"))
	if modelID == "" {
		jsonError(c, http.StatusBadRequest, "modelId is required.")
		return
	}
	usage, err := h.chatUsage.GetContextUsage(c.Request().Context(), sessionID, modelID)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, usage)
}

func (h *HTTPController) CompactContext(c WebContext) {
	var req struct {
		ModelID string `json:"modelId"`
	}
	if !bindJSONOrBadRequest(c, &req, "modelId is required.") {
		return
	}
	if strings.TrimSpace(req.ModelID) == "" {
		jsonError(c, http.StatusBadRequest, "modelId is required.")
		return
	}
	result, err := h.chatUsage.CompactContext(c.Request().Context(), c.Param("id"), req.ModelID)
	if err != nil {
		if errors.Is(err, chatsvc.ErrTurnBusy) {
			jsonError(c, http.StatusConflict, err.Error())
			return
		}
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (h *HTTPController) SearchChats(c WebContext) {
	query := strings.TrimSpace(c.Query("q"))
	if len([]rune(query)) > 100 {
		jsonError(c, http.StatusBadRequest, "Search query must be at most 100 characters.")
		return
	}
	scope := c.Query("scope")
	if scope == "" {
		scope = "all"
	}
	if scope != "all" && scope != "titles" && scope != "messages" && scope != "code" {
		jsonError(c, http.StatusBadRequest, "Invalid search scope.")
		return
	}
	archivedFilter := c.Query("archived")
	if archivedFilter == "" {
		archivedFilter = "all"
	}
	if archivedFilter != "all" && archivedFilter != "active" && archivedFilter != "archived" {
		jsonError(c, http.StatusBadRequest, "Invalid archive filter.")
		return
	}
	limit, offset := 30, 0
	for key, target := range map[string]*int{"limit": &limit, "offset": &offset} {
		if raw := c.Query(key); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 0 || (key == "limit" && value == 0) {
				jsonError(c, http.StatusBadRequest, "Invalid search pagination.")
				return
			}
			*target = value
		}
	}
	if limit > 50 {
		limit = 50
	}
	var (
		result sessionsvc.SearchResult
		err    error
	)
	if filtered, ok := h.sessions.(interface {
		SearchWithFilter(ctx context.Context, query, scope, archivedFilter string, limit, offset int) (sessionsvc.SearchResult, error)
	}); ok {
		result, err = filtered.SearchWithFilter(c.Request().Context(), query, scope, archivedFilter, limit, offset)
	} else {
		result, err = h.sessions.Search(c.Request().Context(), query, scope, limit, offset)
	}
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (h *HTTPController) GetSession(c WebContext) {
	session, err := h.sessions.Get(c.Request().Context(), c.Param("id"))
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, session)
}

// sweepSessionAttachments drops retained files that no message of the session references any more.
func (h *HTTPController) sweepSessionAttachments(ctx context.Context, sessionID string) {
	if h.chatUploads == nil {
		return
	}
	referenced, err := h.sessions.ListSessionAttachments(ctx, sessionID)
	if err != nil {
		logging.Warn("session_attachment_list_failed", "session", sessionID, "err", err)
		return
	}
	if err := h.chatUploads.SweepSession(sessionID, referenced); err != nil {
		logging.Warn("session_attachment_sweep_failed", "session", sessionID, "err", err)
	}
}

func (h *HTTPController) SearchSessionContent(c WebContext) {
	query := strings.TrimSpace(c.Query("q"))
	if len([]rune(query)) > 100 {
		jsonError(c, http.StatusBadRequest, "Search query must be at most 100 characters.")
		return
	}
	result, err := h.sessions.FindContent(c.Request().Context(), c.Param("id"), query)
	if errors.Is(err, apperrors.ErrNotFound) {
		jsonError(c, http.StatusNotFound, "Session not found.")
		return
	}
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}
