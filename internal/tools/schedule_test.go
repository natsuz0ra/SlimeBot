package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"slimebot/internal/domain"
	schedulesvc "slimebot/internal/services/schedule"
)

type scheduleTargetLister struct{}

func (scheduleTargetLister) ListDeliverableTargets(context.Context) ([]domain.DeliverablePlatformTarget, error) {
	return []domain.DeliverablePlatformTarget{{
		Platform: "qqbot", ProactivePushMode: "context_required", HasHomeChannel: true,
		Status:      domain.MessagePlatformStatus{State: "connected"},
		RecentChats: []domain.DeliverablePlatformChat{{ChatID: "c2c:peer"}},
	}}, nil
}

func TestScheduleToolDeliveryFieldsRunsAndTargets(t *testing.T) {
	service := schedulesvc.NewService(schedulesvc.NewMemoryStore(), nil, schedulesvc.Options{
		KnownPlatform: func(platform string) bool { return platform == "qqbot" },
	})
	ctx := WithTurnToolRuntime(t.Context(), TurnToolRuntime{
		Schedule: service, SessionID: "source", PlatformDeliveryTargets: scheduleTargetLister{},
		PlatformOrigin: &domain.ScheduledTaskDeliveryOrigin{Platform: "qqbot", ConfigID: "bot", ChatID: "c2c:peer", ThreadID: "original-thread"},
	})
	tool := &scheduleTool{}
	run := func(command string, params map[string]any) string {
		t.Helper()
		result, err := tool.Execute(ctx, command, params)
		if err != nil || result.Error != "" {
			t.Fatalf("%s = %+v, %v", command, result, err)
		}
		return result.Output
	}
	params := map[string]any{
		"name": "Reminder", "prompt": "check", "schedule_kind": "interval", "interval_minutes": 30,
		"delivery_target": "origin", "delivery_thread_id": "custom-thread", "working_directory": "/project", "timezone": "Asia/Shanghai",
	}
	raw := run("create", params)
	var task domain.ScheduledTask
	if err := json.Unmarshal([]byte(raw), &task); err != nil || task.DeliveryTarget != "origin" || task.DeliveryThreadID != "custom-thread" || task.WorkingDirectory != "/project" || task.Timezone != "Asia/Shanghai" {
		t.Fatalf("created = %s, %v", raw, err)
	}
	stored, err := service.Get(ctx, task.ID)
	if err != nil || !strings.Contains(stored.DeliveryOriginJSON, "c2c:peer") || strings.Contains(raw, "original-thread") {
		t.Fatalf("origin storage/response mismatch: %+v, %v", stored, err)
	}
	raw = run("update", map[string]any{"task_id": task.ID, "delivery_target": "qqbot:c2c:peer", "delivery_thread_id": "", "working_directory": "/changed", "timezone": "UTC"})
	if err := json.Unmarshal([]byte(raw), &task); err != nil || task.DeliveryTarget != "qqbot:c2c:peer" || task.WorkingDirectory != "/changed" || task.Timezone != "UTC" {
		t.Fatalf("updated = %s, %v", raw, err)
	}
	if !strings.Contains(raw, `"deliveryTarget":"qqbot:c2c:peer"`) || strings.Contains(raw, "deliveryThreadId") {
		t.Fatalf("update did not preserve colon or clear thread: %s", raw)
	}
	if err := service.MarkRunComplete(ctx, task.ID, schedulesvc.RunResult{
		Success: true, Answer: " <!-- PLAN_START -->\nReport", DeliveryStatus: "failed",
		DeliveryResolvedTarget: task.DeliveryTarget, DeliveryError: "Platform disconnected.",
	}); err != nil {
		t.Fatal(err)
	}
	var page domain.ScheduledTaskRunPage
	raw = run("runs", map[string]any{"task_id": task.ID, "status": "ok", "limit": 1})
	if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Runs) != 1 || page.Runs[0].Answer != "Report" || page.Runs[0].Status != "ok" || page.Runs[0].DeliveryStatus != "failed" || page.Runs[0].DeliveryError != "Platform disconnected." {
		t.Fatalf("runs = %s, %v", raw, err)
	}
	if targets := run("targets", nil); !strings.Contains(targets, "context_required") || !strings.Contains(targets, "c2c:peer") {
		t.Fatalf("targets = %s", targets)
	}
	delete(params, "delivery_target")
	if raw := run("create", params); !strings.Contains(raw, `"deliveryTarget":"local"`) {
		t.Fatalf("platform origin changed the default = %s", raw)
	}
}

func TestScheduleToolCreateAndList(t *testing.T) {
	store := schedulesvc.NewMemoryStore()
	service := schedulesvc.NewService(store, nil, schedulesvc.Options{Now: func() time.Time {
		return time.Date(2026, 5, 23, 9, 0, 0, 0, time.Local)
	}})
	ctx := WithScheduleService(context.Background(), service)

	tool := &scheduleTool{}
	result, err := tool.Execute(ctx, "create", map[string]any{
		"name":             "每日摘要",
		"prompt":           "总结项目状态",
		"session_id":       "session-1",
		"schedule_kind":    "interval",
		"interval_minutes": float64(60),
	})
	if err != nil {
		t.Fatalf("Execute create failed: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("create returned error: %s", result.Error)
	}
	var created domain.ScheduledTask
	if err := json.Unmarshal([]byte(result.Output), &created); err != nil {
		t.Fatalf("decode create output failed: %v", err)
	}
	if created.Name != "每日摘要" {
		t.Fatalf("name = %q, want 每日摘要", created.Name)
	}

	result, err = tool.Execute(ctx, "list", map[string]any{})
	if err != nil {
		t.Fatalf("Execute list failed: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("list returned error: %s", result.Error)
	}
	var listed []domain.ScheduledTask
	if err := json.Unmarshal([]byte(result.Output), &listed); err != nil {
		t.Fatalf("decode list output failed: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != created.ID {
		t.Fatalf("listed tasks = %+v, want created task", listed)
	}
}

func TestScheduleToolCreateDefaultsToCurrentSession(t *testing.T) {
	store := schedulesvc.NewMemoryStore()
	service := schedulesvc.NewService(store, nil, schedulesvc.Options{Now: func() time.Time {
		return time.Date(2026, 5, 23, 9, 0, 0, 0, time.Local)
	}})
	ctx := WithCurrentSessionID(WithScheduleService(context.Background(), service), "current-session")

	tool := &scheduleTool{}
	result, err := tool.Execute(ctx, "create", map[string]any{
		"name":             "提醒",
		"prompt":           "提醒我喝水",
		"schedule_kind":    "interval",
		"interval_minutes": float64(60),
	})
	if err != nil {
		t.Fatalf("Execute create failed: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("create returned error: %s", result.Error)
	}
	var created domain.ScheduledTask
	if err := json.Unmarshal([]byte(result.Output), &created); err != nil {
		t.Fatalf("decode create output failed: %v", err)
	}
	if created.SessionID != "current-session" {
		t.Fatalf("session ID = %q, want current-session", created.SessionID)
	}
}

func TestScheduleToolUpdateIntervalMinutesWithoutScheduleKind(t *testing.T) {
	store := schedulesvc.NewMemoryStore()
	service := schedulesvc.NewService(store, nil, schedulesvc.Options{Now: func() time.Time {
		return time.Date(2026, 5, 23, 9, 0, 0, 0, time.Local)
	}})
	ctx := WithScheduleService(context.Background(), service)
	tool := &scheduleTool{}
	created := mustCreateScheduledTask(t, tool, ctx, map[string]any{
		"name":             "轮询",
		"prompt":           "总结状态",
		"session_id":       "session-1",
		"schedule_kind":    "interval",
		"interval_minutes": float64(30),
	})

	result, err := tool.Execute(ctx, "update", map[string]any{
		"task_id":          created.ID,
		"interval_minutes": float64(120),
	})
	if err != nil {
		t.Fatalf("Execute update failed: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("update returned error: %s", result.Error)
	}
	var updated domain.ScheduledTask
	if err := json.Unmarshal([]byte(result.Output), &updated); err != nil {
		t.Fatalf("decode update output failed: %v", err)
	}
	if updated.IntervalMinutes != 120 {
		t.Fatalf("interval minutes = %d, want 120", updated.IntervalMinutes)
	}
}

func TestScheduleToolUpdateOneShotRunAtWithoutScheduleKind(t *testing.T) {
	store := schedulesvc.NewMemoryStore()
	service := schedulesvc.NewService(store, nil, schedulesvc.Options{Now: func() time.Time {
		return time.Date(2026, 5, 23, 9, 0, 0, 0, time.Local)
	}})
	ctx := WithScheduleService(context.Background(), service)
	tool := &scheduleTool{}
	created := mustCreateScheduledTask(t, tool, ctx, map[string]any{
		"name":          "提醒",
		"prompt":        "提醒我喝水",
		"session_id":    "session-1",
		"schedule_kind": "once",
		"run_at":        "2026-05-23T10:00:00+08:00",
	})

	result, err := tool.Execute(ctx, "update", map[string]any{
		"task_id": created.ID,
		"run_at":  "2026-05-23T11:00:00+08:00",
	})
	if err != nil {
		t.Fatalf("Execute update failed: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("update returned error: %s", result.Error)
	}
	var updated domain.ScheduledTask
	if err := json.Unmarshal([]byte(result.Output), &updated); err != nil {
		t.Fatalf("decode update output failed: %v", err)
	}
	want, _ := time.Parse(time.RFC3339, "2026-05-23T11:00:00+08:00")
	if updated.RunAt == nil || !updated.RunAt.Equal(want) {
		t.Fatalf("run_at = %s, want %s", updated.RunAt, want)
	}
}

func TestScheduleToolUpdateCronExprWithoutScheduleKind(t *testing.T) {
	store := schedulesvc.NewMemoryStore()
	service := schedulesvc.NewService(store, nil, schedulesvc.Options{Now: func() time.Time {
		return time.Date(2026, 5, 23, 9, 0, 0, 0, time.Local)
	}})
	ctx := WithScheduleService(context.Background(), service)
	tool := &scheduleTool{}
	created := mustCreateScheduledTask(t, tool, ctx, map[string]any{
		"name":          "工作日摘要",
		"prompt":        "总结状态",
		"session_id":    "session-1",
		"schedule_kind": "cron",
		"cron_expr":     "0 9 * * 1-5",
	})

	result, err := tool.Execute(ctx, "update", map[string]any{
		"task_id":   created.ID,
		"cron_expr": "30 18 * * 1-5",
	})
	if err != nil {
		t.Fatalf("Execute update failed: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("update returned error: %s", result.Error)
	}
	var updated domain.ScheduledTask
	if err := json.Unmarshal([]byte(result.Output), &updated); err != nil {
		t.Fatalf("decode update output failed: %v", err)
	}
	if updated.CronExpr != "30 18 * * 1-5" {
		t.Fatalf("cron_expr = %q, want 30 18 * * 1-5", updated.CronExpr)
	}
}

func TestScheduleToolUpdateScheduleKindRequiresFields(t *testing.T) {
	store := schedulesvc.NewMemoryStore()
	service := schedulesvc.NewService(store, nil, schedulesvc.Options{Now: func() time.Time {
		return time.Date(2026, 5, 23, 9, 0, 0, 0, time.Local)
	}})
	ctx := WithScheduleService(context.Background(), service)
	tool := &scheduleTool{}
	created := mustCreateScheduledTask(t, tool, ctx, map[string]any{
		"name":             "轮询",
		"prompt":           "总结状态",
		"session_id":       "session-1",
		"schedule_kind":    "interval",
		"interval_minutes": float64(30),
	})

	result, err := tool.Execute(ctx, "update", map[string]any{
		"task_id":       created.ID,
		"schedule_kind": "once",
	})
	if err != nil {
		t.Fatalf("Execute update failed: %v", err)
	}
	if result.Error == "" {
		t.Fatal("update should require run_at when changing to once schedule")
	}
}

func mustCreateScheduledTask(t *testing.T, tool *scheduleTool, ctx context.Context, params map[string]any) domain.ScheduledTask {
	t.Helper()
	result, err := tool.Execute(ctx, "create", params)
	if err != nil {
		t.Fatalf("Execute create failed: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("create returned error: %s", result.Error)
	}
	var created domain.ScheduledTask
	if err := json.Unmarshal([]byte(result.Output), &created); err != nil {
		t.Fatalf("decode create output failed: %v", err)
	}
	return created
}
