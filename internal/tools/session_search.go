package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
)

type sessionSearchTool struct{}

func init() { Register(&sessionSearchTool{}) }

func (*sessionSearchTool) Name() string { return constants.SessionSearchTool }

func (*sessionSearchTool) Description() string {
	return "Read and search past conversation sessions."
}

func (*sessionSearchTool) Commands() []Command {
	return []Command{{
		Name: "search",
		Description: "Search past conversations by keyword or phrase. With session_id, search only its messages, " +
			"read its transcript if query is omitted, or scroll around an anchor if one is supplied. " +
			"Omit query and session_id to browse recent chats. Cross-session results exclude the current chat.",
		Params: []CommandParam{
			{Name: "query", Description: "Keywords or phrase. All whitespace-separated terms must match.", Example: "workspace rollback"},
			{Name: "session_id", Description: "Session to search, read, or scroll."},
			{Name: "around_message_id", Description: "Message ID to scroll around. Requires session_id and takes precedence over around_seq."},
			{Name: "around_seq", Description: "Message sequence number to scroll around. Requires session_id.",
				Schema: map[string]any{"type": "integer", "minimum": 1}},
			{Name: "window", Description: "Messages on each side of the scroll anchor. Default 3, maximum 10.",
				Schema: map[string]any{"type": "integer", "minimum": 1}},
			{Name: "since", Description: "Browse and discovery only. Minimum session update time, as a relative duration, ISO date (UTC), or RFC3339 timestamp.", Example: "7d"},
			{Name: "working_directory", Description: "Browse and discovery only. Match sessions whose working directory contains this text."},
			{Name: "exclude_session_ids", Description: "Session IDs to exclude from browse and discovery. First 20 apply.",
				Schema: map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
			{Name: "include_task_runs", Description: "Include scheduled task runs after ordinary chats. Defaults to true for discovery and false for browse.",
				Schema: map[string]any{"type": "boolean"}},
			{Name: "offset", Description: "Messages to skip in read mode, from the newest end when tail is true.",
				Schema: map[string]any{"type": "integer", "minimum": 0}},
			{Name: "tail", Description: "Read from the newest end. Messages are always returned in chronological sequence.",
				Schema: map[string]any{"type": "boolean"}},
			{Name: "limit", Description: "Result count. Defaults to 10 for browse, 5 for search, and 20 for read. Maximum 50 for read and 20 for browse or search.",
				Schema: map[string]any{"type": "integer", "minimum": 1}},
		},
	}}
}

type sessionSearchOutput struct {
	Mode                   string                         `json:"mode"`
	CurrentSessionExcluded bool                           `json:"current_session_excluded"`
	SessionID              string                         `json:"session_id,omitempty"`
	Sessions               *[]domain.SessionSearchSession `json:"sessions,omitempty"`
	Messages               *[]domain.SessionSearchMessage `json:"messages,omitempty"`
	Total                  int                            `json:"total"`
	HasMore                bool                           `json:"has_more"`
	Offset                 *int                           `json:"offset,omitempty"`
	Tail                   bool                           `json:"tail,omitempty"`
	Hint                   string                         `json:"hint,omitempty"`
}

func (*sessionSearchTool) Execute(ctx context.Context, command string, params map[string]any) (*ExecuteResult, error) {
	if strings.TrimSpace(command) != "search" {
		return &ExecuteResult{Error: "unknown session_search command"}, nil
	}
	runtime := turnToolRuntimeFromContext(ctx)
	if runtime.SessionSearch == nil {
		return &ExecuteResult{Error: "session search store is not initialized"}, nil
	}
	output, err := runSessionSearch(ctx, runtime, params)
	if errors.Is(err, apperrors.ErrNotFound) {
		if output.Mode == "scroll" {
			return &ExecuteResult{Error: "session or anchor message not found"}, nil
		}
		return &ExecuteResult{Error: "session not found"}, nil
	}
	if err != nil {
		return &ExecuteResult{Error: err.Error()}, nil
	}
	body, err := json.Marshal(output)
	if err != nil {
		return nil, err
	}
	return &ExecuteResult{Output: string(body)}, nil
}

func runSessionSearch(ctx context.Context, runtime TurnToolRuntime, params map[string]any) (sessionSearchOutput, error) {
	var output sessionSearchOutput
	query := paramStringTrim(params, "query")
	sessionID := paramStringTrim(params, "session_id")
	anchorID := paramStringTrim(params, "around_message_id")
	anchorSeq, err := sessionSearchInt(params, "around_seq")
	if err != nil {
		return output, err
	}
	store := runtime.SessionSearch
	if sessionID == "" {
		if anchorID != "" || anchorSeq > 0 {
			return output, fmt.Errorf("session_id is required to scroll around a message")
		}
		filters, err := sessionSearchFilters(params, runtime.SessionID)
		if err != nil {
			return output, err
		}
		var page domain.SessionSearchPage[domain.SessionSearchSession]
		if query == "" {
			output.Mode = "browse"
			page, err = store.ListSearchableSessions(ctx, filters)
		} else {
			output.Mode = "discover"
			page, err = store.SearchSessions(ctx, query, filters)
		}
		output.CurrentSessionExcluded = filters.CurrentSessionID != ""
		output.Sessions = &page.Items
		output.Total, output.HasMore = page.Total, page.HasMore
		return output, err
	}

	output.SessionID = sessionID
	var page domain.SessionSearchPage[domain.SessionSearchMessage]
	switch {
	case anchorID != "" || anchorSeq > 0:
		output.Mode = "scroll"
		window, err := sessionSearchInt(params, "window")
		if err != nil {
			return output, err
		}
		page, err = store.ScrollSessionMessages(ctx, sessionID, anchorID, int64(anchorSeq), window)
		if err != nil {
			return output, err
		}
	case query != "":
		output.Mode = "search_in_session"
		limit, err := sessionSearchInt(params, "limit")
		if err != nil {
			return output, err
		}
		page, err = store.SearchSessionMessages(ctx, sessionID, query, limit)
		if err != nil {
			return output, err
		}
	default:
		output.Mode = "read"
		limit, err := sessionSearchInt(params, "limit")
		if err != nil {
			return output, err
		}
		offset, err := sessionSearchInt(params, "offset")
		if err != nil {
			return output, err
		}
		tail, _, err := paramBool(params, "tail")
		if err != nil {
			return output, err
		}
		output.Offset, output.Tail = &offset, tail
		page, err = store.ReadSessionMessages(ctx, sessionID, offset, limit, tail)
		if err != nil {
			return output, err
		}
		for _, message := range page.Items {
			if message.Truncated {
				output.Hint = "Use around_message_id to scroll around a truncated message and see a longer excerpt."
				break
			}
		}
	}
	output.Messages = &page.Items
	output.Total, output.HasMore = page.Total, page.HasMore
	return output, nil
}

func sessionSearchFilters(params map[string]any, currentSessionID string) (domain.SessionSearchFilters, error) {
	filters := domain.SessionSearchFilters{
		CurrentSessionID: currentSessionID,
		WorkingDirectory: paramStringTrim(params, "working_directory"),
	}
	var err error
	filters.Limit, err = sessionSearchInt(params, "limit")
	if err != nil {
		return filters, err
	}
	if value := paramStringTrim(params, "since"); value != "" {
		since, err := parseSessionSearchSince(value, time.Now())
		if err != nil {
			return filters, err
		}
		filters.Since = &since
	}
	if _, err := decodeParamInto(params, "exclude_session_ids", &filters.ExcludeSessionIDs); err != nil {
		return filters, fmt.Errorf("exclude_session_ids must be an array of strings")
	}
	filters.ExcludeSessionIDs = filters.ExcludeSessionIDs[:min(len(filters.ExcludeSessionIDs), 20)]
	for i, id := range filters.ExcludeSessionIDs {
		filters.ExcludeSessionIDs[i] = strings.TrimSpace(id)
	}
	includeTaskRuns, present, err := paramBool(params, "include_task_runs")
	if present {
		filters.IncludeTaskRuns = &includeTaskRuns
	}
	return filters, err
}

func sessionSearchInt(params map[string]any, key string) (int, error) {
	number, _, err := paramInt(params, key)
	if err != nil {
		return 0, err
	}
	if raw, ok := params[key].(float64); ok && raw != float64(number) {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	if number < 0 {
		return 0, fmt.Errorf("%s must be non-negative", key)
	}
	return number, nil
}

func parseSessionSearchSince(value string, now time.Time) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if date, err := time.Parse(layout, value); err == nil {
			return date.UTC(), nil
		}
	}
	if duration, err := time.ParseDuration(value); err == nil && duration >= 0 {
		return now.Add(-duration).UTC(), nil
	}
	if len(value) > 1 {
		unit := time.Duration(0)
		switch value[len(value)-1] {
		case 'd':
			unit = 24 * time.Hour
		case 'w':
			unit = 7 * 24 * time.Hour
		}
		if unit > 0 {
			number, err := strconv.ParseInt(value[:len(value)-1], 10, 64)
			if err == nil && number >= 0 && number <= math.MaxInt64/int64(unit) {
				return now.Add(-time.Duration(number) * unit).UTC(), nil
			}
		}
	}
	return time.Time{}, fmt.Errorf("since must be a non-negative duration (for example 24h, 7d, or 2w), an ISO date, or an RFC3339 timestamp")
}
