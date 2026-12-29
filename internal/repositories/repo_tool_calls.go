package repositories

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"

	"github.com/google/uuid"
	"gorm.io/gorm/clause"
)

func (r *Repository) UpsertToolCallStart(ctx context.Context, input domain.ToolCallStartRecordInput) error {
	paramsJSONBytes, err := json.Marshal(input.Params)
	if err != nil {
		return err
	}
	paramsJSON := string(paramsJSONBytes)

	startedAt := input.StartedAt
	if startedAt.IsZero() {
		startedAt = time.Now()
	}

	record := domain.ToolCallRecord{
		ID:               uuid.NewString(),
		SessionID:        input.SessionID,
		RequestID:        input.RequestID,
		ToolCallID:       input.ToolCallID,
		ToolName:         input.ToolName,
		Command:          input.Command,
		ModelFuncName:    strings.TrimSpace(input.ModelFuncName),
		ParamsJSON:       paramsJSON,
		Status:           input.Status,
		RequiresApproval: input.RequiresApproval,
		ParentToolCallID: strings.TrimSpace(input.ParentToolCallID),
		SubagentRunID:    strings.TrimSpace(input.SubagentRunID),
		StartedAt:        startedAt,
	}
	return r.dbWithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "session_id"},
			{Name: "request_id"},
			{Name: "tool_call_id"},
		},
		DoUpdates: clause.Assignments(map[string]any{
			"tool_name":            input.ToolName,
			"command":              input.Command,
			"model_func_name":      strings.TrimSpace(input.ModelFuncName),
			"params_json":          paramsJSON,
			"status":               input.Status,
			"requires_approval":    input.RequiresApproval,
			"parent_tool_call_id":  record.ParentToolCallID,
			"subagent_run_id":      record.SubagentRunID,
			"started_at":           startedAt,
			"finished_at":          nil,
			"output":               "",
			"error":                "",
			"metadata_json":        "",
			"assistant_message_id": nil,
			"updated_at":           time.Now(),
		}),
	}).Create(&record).Error
}

func (r *Repository) FinishOpenToolCallsForRequest(ctx context.Context, sessionID, requestID, errorMessage string) error {
	trimmedError := strings.TrimSpace(errorMessage)
	if trimmedError == "" {
		trimmedError = "Execution cancelled."
	}
	now := time.Now()
	return r.dbWithContext(ctx).Model(&domain.ToolCallRecord{}).
		Where("session_id = ? AND request_id = ?", sessionID, requestID).
		Where("status IN ?", []string{constants.ToolCallStatusPending, constants.ToolCallStatusReviewing, constants.ToolCallStatusExecuting}).
		Updates(map[string]any{
			"status":      constants.ToolCallStatusError,
			"error":       trimmedError,
			"finished_at": now,
			"updated_at":  now,
		}).
		Error
}

func (r *Repository) UpdateToolCallResult(ctx context.Context, input domain.ToolCallResultRecordInput) error {
	metadataJSON := ""
	if input.Metadata != nil {
		if b, err := json.Marshal(input.Metadata); err == nil {
			metadataJSON = string(b)
		} else {
			return err
		}
	}
	updates := map[string]any{
		"status":        input.Status,
		"output":        input.Output,
		"error":         input.Error,
		"metadata_json": metadataJSON,
		"updated_at":    time.Now(),
		"finished_at":   input.FinishedAt,
	}
	if input.FinishedAt.IsZero() {
		updates["finished_at"] = time.Now()
	}

	return r.dbWithContext(ctx).Model(&domain.ToolCallRecord{}).
		Where("session_id = ? AND request_id = ? AND tool_call_id = ?", input.SessionID, input.RequestID, input.ToolCallID).
		Updates(updates).
		Error
}

func (r *Repository) BindToolCallsToAssistantMessage(ctx context.Context, sessionID, requestID, assistantMessageID string) error {
	return r.dbWithContext(ctx).Model(&domain.ToolCallRecord{}).
		Where("session_id = ? AND request_id = ?", sessionID, requestID).
		Updates(map[string]any{
			"assistant_message_id": assistantMessageID,
			"updated_at":           time.Now(),
		}).
		Error
}

func (r *Repository) GetToolCallOutput(ctx context.Context, sessionID, messageID, toolCallID string) (string, error) {
	var records []domain.ToolCallRecord
	err := r.dbWithContext(ctx).Select("output").
		Where("session_id = ? AND assistant_message_id = ? AND tool_call_id = ?", sessionID, messageID, toolCallID).
		Where("EXISTS (SELECT 1 FROM messages WHERE id = ? AND session_id = ? AND role = 'assistant')", messageID, sessionID).
		Limit(2).Find(&records).Error
	if err != nil {
		return "", err
	}
	switch len(records) {
	case 0:
		return "", apperrors.ErrNotFound
	case 1:
		return records[0].Output, nil
	default:
		return "", apperrors.ErrConflict
	}
}

func (r *Repository) ListSessionToolCallRecordsByAssistantMessageIDs(ctx context.Context, sessionID string, messageIDs []string) ([]domain.ToolCallRecord, error) {
	return r.ListHistoryToolCalls(ctx, sessionID, messageIDs, false)
}

// Only defer outputs that the detail route can uniquely address. SQLite's
// octet_length reads the byte length from the record header without loading text.
const historyToolColumns = `tool_call_records.*, CASE
 WHEN tool_name = 'exec' AND command = 'run' AND status = ?
  AND coalesce(error, '') = '' AND coalesce(parent_tool_call_id, '') = ''
  AND coalesce(subagent_run_id, '') = '' AND trim(tool_call_id) <> ''
  AND octet_length(output) >= 4096
  AND NOT EXISTS (
   SELECT 1 FROM tool_call_records other
   WHERE other.session_id = tool_call_records.session_id
    AND other.assistant_message_id = tool_call_records.assistant_message_id
    AND other.tool_call_id = tool_call_records.tool_call_id
    AND other.id <> tool_call_records.id
  )
 THEN 1 ELSE 0 END AS output_deferred`

const compactToolProjection = `assistant_message_id, tool_call_id, tool_name, command, params_json,
 status, requires_approval, parent_tool_call_id, subagent_run_id, error, metadata_json, started_at, finished_at,
 CASE WHEN output_deferred THEN '' ELSE output END AS output, output_deferred`

func (r *Repository) ListHistoryToolCalls(ctx context.Context, sessionID string, messageIDs []string, compact bool) ([]domain.ToolCallRecord, error) {
	if len(messageIDs) == 0 {
		return []domain.ToolCallRecord{}, nil
	}
	var records []domain.ToolCallRecord
	for start := 0; start < len(messageIDs); start += 500 {
		var batch []domain.ToolCallRecord
		db := r.dbWithContext(ctx)
		query := db.Model(&domain.ToolCallRecord{}).Where("session_id = ?", sessionID).Where("assistant_message_id IN ?", messageIDs[start:min(start+500, len(messageIDs))])
		if compact {
			rows := query.Select(historyToolColumns, constants.ToolCallStatusCompleted)
			query = db.Table("(?) AS calls", rows).Select(compactToolProjection)
		}
		if err := query.Order("started_at asc").Order("created_at asc").Find(&batch).Error; err != nil {
			return nil, err
		}
		records = append(records, batch...)
	}
	return records, nil
}
