package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/logging"
	"slimebot/internal/platforms"
	chatsvc "slimebot/internal/services/chat"
	schedulesvc "slimebot/internal/services/schedule"

	"github.com/google/uuid"
)

type scheduleChatRunner struct {
	core      *Core
	deliverer ScheduledResultDeliverer
}

type ScheduledResultDeliverer interface {
	SendProactive(context.Context, platforms.ProactiveSendRequest) (string, error)
}

const ScheduledTurnTimeout = 30 * time.Minute

func (r scheduleChatRunner) RunScheduledTask(ctx context.Context, task domain.ScheduledTask) schedulesvc.RunResult {
	result := r.runScheduledTurn(ctx, task)
	result.Answer = strings.TrimSpace(domain.StripContentMarkers(result.Answer))
	r.deliverResult(ctx, task, &result)
	return result
}

func (r scheduleChatRunner) runScheduledTurn(ctx context.Context, task domain.ScheduledTask) schedulesvc.RunResult {
	startedAt := time.Now()
	requestID := uuid.NewString()
	result := schedulesvc.RunResult{
		RequestID: requestID,
		StartedAt: startedAt,
	}
	modelID, err := r.resolveModelID(ctx, task.ModelConfigID)
	if err != nil {
		result.Success = false
		result.Error = err.Error()
		result.FinishedAt = time.Now()
		return result
	}
	workingDirectory := task.WorkingDirectory
	if source, sourceErr := r.core.Repo.GetSessionByID(ctx, task.SessionID); sourceErr == nil && workingDirectory == "" {
		workingDirectory = source.WorkingDirectory
	}
	session, err := r.core.Repo.CreateTaskRunContext(ctx, task.Name, workingDirectory)
	if err != nil {
		result.Success = false
		result.Error = err.Error()
		result.FinishedAt = time.Now()
		return result
	}
	result.SessionID = session.ID
	runCtx, cancel := context.WithTimeout(ctx, ScheduledTurnTimeout)
	defer cancel()
	approvalMode := strings.TrimSpace(task.ApprovalMode)
	if approvalMode == "" || approvalMode == constants.ApprovalModeAuto {
		approvalMode = constants.ApprovalModeScheduledAuto
	}
	streamResult, err := r.core.ChatService.RunTurn(runCtx, chatsvc.ChatTurnRequest{
		SessionID: session.ID, RequestID: requestID, ReceivedAt: startedAt,
		Content: buildScheduledTaskPrompt(task, startedAt), DisplayContent: task.Prompt, ModelID: modelID,
		Surface: constants.ClientSurfaceScheduled, ThinkingLevel: task.ThinkingLevel, ApprovalModeOverride: approvalMode,
	}, chatsvc.AgentCallbacks{})
	result.FinishedAt = time.Now()
	if err != nil {
		result.Success = false
		result.Error = err.Error()
		return result
	}
	result.Success = true
	if streamResult != nil {
		result.Answer = streamResult.Answer
	}
	return result
}

func (r scheduleChatRunner) deliverResult(ctx context.Context, task domain.ScheduledTask, result *schedulesvc.RunResult) {
	if task.DeliveryTarget == "" || task.DeliveryTarget == domain.ScheduledTaskDeliveryLocal {
		return
	}
	if result.Success && result.Answer == "[SILENT]" {
		result.DeliveryStatus = domain.ScheduledTaskDeliverySkippedSilent
		return
	}
	result.DeliveryStatus = domain.ScheduledTaskDeliveryFailed
	if r.deliverer == nil {
		result.DeliveryError = "Message platform delivery is unavailable."
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	platform, chatID, _ := strings.Cut(task.DeliveryTarget, ":")
	req := platforms.ProactiveSendRequest{Platform: platform, ChatID: chatID, ThreadID: task.DeliveryThreadID}
	if task.DeliveryTarget == domain.ScheduledTaskDeliveryOriginTarget {
		origin, err := r.core.ScheduleService.ResolveDeliveryOrigin(ctx, task)
		if err != nil {
			result.DeliveryError = err.Error()
			return
		}
		req.Platform, req.ChatID, req.ConfigID = origin.Platform, origin.ChatID, origin.ConfigID
		req.Metadata = origin.Metadata
		if req.ThreadID == "" {
			req.ThreadID = origin.ThreadID
		} else if req.ThreadID != origin.ThreadID && req.Platform == "email" {
			delete(req.Metadata, "messageId")
			delete(req.Metadata, "references")
		}
	}
	if result.Success {
		answer := result.Answer
		if answer == "" {
			answer = "Task completed with no output."
			if strings.HasPrefix(strings.ToLower(r.core.platformLanguage(ctx)), "zh") {
				answer = "任务已完成，无输出。"
			}
		}
		req.Text = fmt.Sprintf("# %s\n\n%s", task.Name, answer)
	} else {
		label := "Scheduled Task Failed"
		if strings.HasPrefix(strings.ToLower(r.core.platformLanguage(ctx)), "zh") {
			label = "定时任务失败"
		}
		req.Text = fmt.Sprintf("# [%s] %s\n\n%s", label, task.Name, result.Error)
	}
	resolved, err := r.deliverer.SendProactive(ctx, req)
	var failure platforms.ProactiveSendError
	if errors.As(err, &failure) && failure.Transient && ctx.Err() == nil {
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
			nextTarget, nextErr := r.deliverer.SendProactive(ctx, req)
			if nextTarget != "" {
				resolved = nextTarget
			}
			err = nextErr
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	result.DeliveryResolvedTarget = resolved
	switch {
	case err == nil:
		result.DeliveryStatus = domain.ScheduledTaskDeliveryDelivered
		r.mirrorDelivery(ctx, resolved, req)
	case errors.As(err, &failure):
		result.DeliveryError = failure.Message
	case errors.Is(err, context.DeadlineExceeded):
		result.DeliveryError = "Message platform delivery timed out."
	case errors.Is(err, context.Canceled):
		result.DeliveryError = "Message platform delivery was canceled."
	default:
		result.DeliveryError = "Message platform delivery failed."
	}
}

func (r scheduleChatRunner) mirrorDelivery(ctx context.Context, resolved string, req platforms.ProactiveSendRequest) {
	platform, chatID, ok := strings.Cut(resolved, ":")
	if !ok || platform == "" || chatID == "" {
		logging.Warn("scheduled_delivery_history_invalid_route", "platform", req.Platform)
		return
	}
	err := r.core.Repo.AddMessageToActivePlatformSession(ctx, platform, strings.TrimSpace(req.ConfigID), chatID, strings.TrimSpace(req.ThreadID), domain.AddMessageInput{
		Role: "assistant", Content: req.Text,
	})
	if err != nil {
		logging.Warn("scheduled_delivery_history_failed", "platform", platform, "err", err)
	}
}

func (r scheduleChatRunner) resolveModelID(ctx context.Context, configured string) (string, error) {
	configured = strings.TrimSpace(configured)
	if configured != "" {
		if _, err := r.core.ChatService.ResolveLLMConfig(ctx, configured); err != nil {
			return "", err
		}
		return configured, nil
	}
	for _, key := range []string{constants.SettingScheduledTaskDefaultModel, constants.SettingDefaultModel} {
		preferred, err := r.core.Repo.GetSetting(ctx, key)
		if err != nil {
			return "", err
		}
		preferred = strings.TrimSpace(preferred)
		if preferred != "" {
			if _, err := r.core.ChatService.ResolveLLMConfig(ctx, preferred); err == nil {
				return preferred, nil
			}
		}
	}
	models, err := r.core.Repo.ListLLMConfigs(ctx)
	if err != nil {
		return "", err
	}
	if len(models) == 0 {
		return "", fmt.Errorf("No available model is configured.")
	}
	return models[0].ID, nil
}

func buildScheduledTaskPrompt(task domain.ScheduledTask, runAt time.Time) string {
	return fmt.Sprintf(`[IMPORTANT: You are running as a scheduled SlimeBot task. Complete the task without asking the user for clarification unless absolutely required. For platform delivery and monitoring or check tasks, write a concise, push-ready report with no conversational filler. If there is nothing actionable or changed to report, output exactly [SILENT] by itself.]

Task name: %s
Scheduled task ID: %s
Run time: %s
Delivery target: %s

Task instructions:
%s`, task.Name, task.ID, runAt.Format(time.RFC3339), scheduledPromptDeliveryTarget(task.DeliveryTarget), task.Prompt)
}

func scheduledPromptDeliveryTarget(target string) string {
	if target == "" || target == domain.ScheduledTaskDeliveryLocal {
		return domain.ScheduledTaskDeliveryLocal
	}
	return "messaging platform"
}
