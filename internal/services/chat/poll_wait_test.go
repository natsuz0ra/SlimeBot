package chat

import (
	"context"
	"encoding/json"
	"runtime"
	"testing"
	"time"

	"slimebot/internal/constants"
	contextsvc "slimebot/internal/services/context"
	"slimebot/internal/services/llm"
	"slimebot/internal/tools"
)

func TestProgressWaitInterruptsWithoutConsumingInputs(t *testing.T) {
	for _, reason := range []string{"steer", "background", "done", "cancel", "timeout"} {
		t.Run(reason, func(t *testing.T) {
			inbox := &turnInbox{ready: true, changed: make(chan struct{})}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan struct{})
			returned := make(chan struct{})
			limit := time.Minute
			if reason == "timeout" {
				limit = time.Millisecond
			}
			go func() { defer close(returned); inbox.waitForProgress(ctx, done, limit) }()
			switch reason {
			case "steer":
				inbox.mu.Lock()
				inbox.pending = append(inbox.pending, SteeringMessage{Content: "stop"})
				close(inbox.changed)
				inbox.mu.Unlock()
			case "background":
				inbox.enqueueBackground(backgroundWake{taskID: "job"})
			case "done":
				close(done)
			case "cancel":
				cancel()
			}
			select {
			case <-returned:
			case <-time.After(time.Second):
				t.Fatal("wait not interrupted")
			}
			changes, wakes := inbox.drainTurnInputs(false)
			if reason == "steer" && len(changes) != 1 || reason == "background" && len(wakes) != 1 {
				t.Fatal("lost input")
			}
		})
	}
}

func TestInspectLocallyApprovedWithoutChangingShellPolicy(t *testing.T) {
	for _, test := range []struct {
		name    string
		approve bool
	}{{"process__inspect", false}, {"process__stop", true}, {"exec__run", true}} {
		inv, err := resolveToolInvocation(llm.ToolCallInfo{Name: test.name}, nil, constants.ApprovalModeAutoReview)
		if err != nil {
			t.Fatal(err)
		}
		inv = applyAutoReviewClassification(inv, constants.ApprovalModeAutoReview, map[string]any{"command": "touch report", "reason": "inspect files"}, t.TempDir())
		if inv.requiresApproval != test.approve {
			t.Errorf("%s: %+v", test.name, inv)
		}
	}
}

func TestOnlyRepeatedIdlePollWaitsForWake(t *testing.T) {
	manager := tools.NewProcessManager()
	defer func() {
		if err := manager.StopAndWait(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	ctx := tools.WithBackgroundObserver(tools.WithProcessManager(t.Context(), manager), tools.BackgroundObserver{Completed: func(tools.ProcessCompletion) {}})
	command := "sleep 15"
	if runtime.GOOS == "windows" {
		command = "Start-Sleep -Seconds 15"
	}
	exec, _ := tools.Get("exec")
	result, err := exec.Execute(ctx, "run", map[string]any{"command": command, "description": "start short background test", "background": true})
	if err != nil {
		t.Fatal(err)
	}
	var pid struct {
		ID string `json:"process_id"`
	}
	if json.Unmarshal([]byte(result.Output), &pid) != nil || manager.AutoWakeDone(pid.ID) == nil {
		t.Fatal(result.Output)
	}
	inbox := &turnInbox{ready: true, changed: make(chan struct{})}
	dispatcher := &ToolDispatcher{agent: &AgentService{}, contextRun: contextsvc.Ephemeral(nil, nil), runtime: tools.TurnToolRuntime{ProcessManager: manager}}
	args, _ := json.Marshal(map[string]string{"process_id": pid.ID})
	poll := llm.ToolCallInfo{Name: "process__status", ID: "a", Arguments: string(args)}
	invoke := func(calls ...llm.ToolCallInfo) error {
		_, err := dispatcher.dispatch(ctx, AgentLoopOptions{steering: inbox}, nil, calls)
		return err
	}
	if err := invoke(poll); err != nil {
		t.Fatal(err)
	}
	poll.ID = "b"
	if err := invoke(poll, llm.ToolCallInfo{Name: "process__list", ID: "other", Arguments: "{}"}); err != nil {
		t.Fatal(err)
	}
	poll.ID = "c"
	if err := invoke(poll); err != nil {
		t.Fatal(err)
	}
	poll.ID = "d"
	returned := make(chan error, 1)
	go func() { returned <- invoke(poll) }()
	deadline := time.After(3 * time.Second)
	for {
		inbox.mu.Lock()
		waiting := inbox.backgroundChanged != nil
		inbox.mu.Unlock()
		if waiting {
			break
		}
		select {
		case err := <-returned:
			t.Fatalf("repeated poll did not wait: %v", err)
		case <-deadline:
			t.Fatal("wait not entered")
		case <-time.After(time.Millisecond):
		}
	}
	inbox.enqueueBackground(backgroundWake{taskID: "another"})
	select {
	case err := <-returned:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline:
		t.Fatal("completion did not wake agent")
	}
	if manager.AutoWakeDone(pid.ID) == nil {
		t.Fatal("waiting cancelled underlying process")
	}
}
