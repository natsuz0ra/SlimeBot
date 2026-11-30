package platforms

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"slimebot/internal/domain"
)

type testConfigSource struct {
	configs []domain.MessagePlatformConfig
}

func (s *testConfigSource) ListMessagePlatformConfigs(context.Context) ([]domain.MessagePlatformConfig, error) {
	return s.configs, nil
}

type testPlatformAdapter struct {
	id    string
	start func(context.Context) error
	stop  func(context.Context) error
	test  func(context.Context) error
}

func (a *testPlatformAdapter) Platform() string                         { return a.id }
func (a *testPlatformAdapter) Start(ctx context.Context) error          { return a.start(ctx) }
func (a *testPlatformAdapter) Stop(ctx context.Context) error           { return a.stop(ctx) }
func (a *testPlatformAdapter) TestConnection(ctx context.Context) error { return a.test(ctx) }

type testWebhookAdapter struct{ *testPlatformAdapter }

func (a *testWebhookAdapter) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer test" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func registerTestAdapter(t *testing.T, manager *Manager, platform string, factory AdapterFactory) {
	t.Helper()
	if err := manager.Register(platform, factory); err != nil {
		t.Fatal(err)
	}
}

func awaitPlatformState(t *testing.T, manager *Manager, platform, state string) PlatformStatus {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		if got := manager.Statuses()[platform]; got.State == state {
			return got
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			t.Fatalf("platform %s state = %+v, want %q", platform, manager.Statuses()[platform], state)
		}
	}
}

func TestManagerReconcilesIndependently(t *testing.T) {
	source := &testConfigSource{configs: []domain.MessagePlatformConfig{
		{Platform: "telegram", IsEnabled: true, AuthConfigJSON: `{"botToken":"one"}`},
		{Platform: "webhook", IsEnabled: true, AuthConfigJSON: `{"secret":"web"}`},
		{Platform: "discord", IsEnabled: true, AuthConfigJSON: `{"botToken":"discord"}`},
		{Platform: "slack", AuthConfigJSON: `{}`},
	}}
	manager := NewManager(source, AdapterDeps{})
	var telegramStarts, telegramLive, webhookStarts atomic.Int32
	registerTestAdapter(t, manager, "telegram", func(raw string, _ AdapterDeps) (RuntimeAdapter, error) {
		return &testPlatformAdapter{id: "telegram",
			start: func(context.Context) error {
				if telegramLive.Add(1) != 1 {
					t.Error("new Telegram instance started before the previous one stopped")
				}
				telegramStarts.Add(1)
				return nil
			},
			stop: func(context.Context) error { telegramLive.Add(-1); return nil }}, nil
	})
	registerTestAdapter(t, manager, "webhook", func(raw string, _ AdapterDeps) (RuntimeAdapter, error) {
		return &testWebhookAdapter{&testPlatformAdapter{id: "webhook",
			start: func(context.Context) error { webhookStarts.Add(1); return nil },
			stop:  func(context.Context) error { return nil }}}, nil
	})
	var discordAttempts atomic.Int32
	registerTestAdapter(t, manager, "discord", func(raw string, _ AdapterDeps) (RuntimeAdapter, error) {
		if discordAttempts.Add(1) == 1 {
			return nil, errors.New("botToken=very-private")
		}
		return &testPlatformAdapter{id: "discord", start: func(context.Context) error { return nil }, stop: func(context.Context) error { return nil }}, nil
	})

	ctx := t.Context()
	if err := manager.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := manager.StopAll(stop); err != nil {
			t.Error(err)
		}
	})
	telegram := awaitPlatformState(t, manager, "telegram", PlatformConnected)
	awaitPlatformState(t, manager, "webhook", PlatformConnected)
	if got := awaitPlatformState(t, manager, "discord", PlatformError); got.LastError == "" || strings.Contains(got.LastError, "very-private") {
		t.Fatalf("unexpected Discord status: %+v", got)
	}
	if got := manager.Statuses()["slack"].State; got != PlatformDisabled {
		t.Fatalf("slack state = %q", got)
	}
	if telegram.ConnectedAt == nil {
		t.Fatal("missing connectedAt")
	}
	originalTime := *telegram.ConnectedAt
	*telegram.ConnectedAt = time.Time{}
	source.configs[0].DisplayName = "New label"
	source.configs[0].AuthConfigJSON = `{ "botToken" : "one" }`
	if err := manager.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if telegramStarts.Load() != 1 || !manager.Statuses()["telegram"].ConnectedAt.Equal(originalTime) {
		t.Fatal("unchanged runtime was replaced or its status was modified by caller")
	}

	source.configs[0].AuthConfigJSON = `{"botToken":"two"}`
	if err := manager.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	awaitPlatformState(t, manager, "telegram", PlatformConnected)
	if telegramStarts.Load() != 2 || telegramLive.Load() != 1 || webhookStarts.Load() != 1 {
		t.Fatalf("starts (telegram/webhook) = %d/%d, live telegram = %d", telegramStarts.Load(), webhookStarts.Load(), telegramLive.Load())
	}

	req := httptest.NewRequest(http.MethodGet, "/webhook", nil)
	rec := httptest.NewRecorder()
	manager.ServeWebhook("webhook", rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("webhook auth response = %d", rec.Code)
	}
	req.Header.Set("Authorization", "Bearer test")
	rec = httptest.NewRecorder()
	manager.ServeWebhook("webhook", rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("webhook response = %d", rec.Code)
	}
	source.configs[1].IsEnabled = false
	if err := manager.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	manager.ServeWebhook("webhook", rec, req)
	if rec.Code != http.StatusNotFound || manager.Statuses()["webhook"].State != PlatformDisabled {
		t.Fatalf("disabled webhook response = %d, statuses = %+v", rec.Code, manager.Statuses())
	}
	source.configs = source.configs[1:]
	if err := manager.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := manager.Statuses()["telegram"]; ok {
		t.Fatal("deleted platform still has a status")
	}
	awaitPlatformState(t, manager, "discord", PlatformConnected)
	if err := manager.StopAll(ctx); err != nil || telegramLive.Load() != 0 || manager.Statuses()["discord"].State != PlatformStopped {
		t.Fatalf("stop error = %v, telegram live = %d, statuses = %+v", err, telegramLive.Load(), manager.Statuses())
	}
}

func TestManagerTestConnectionUsesDraftWithoutStarting(t *testing.T) {
	manager := NewManager(&testConfigSource{}, AdapterDeps{})
	registerTestAdapter(t, manager, "telegram", func(raw string, _ AdapterDeps) (RuntimeAdapter, error) {
		return &testPlatformAdapter{id: "telegram", test: func(context.Context) error {
			if ParseTelegramBotToken(raw) == "live" {
				return nil
			}
			return errors.New("upstream URL contains " + raw)
		}}, nil
	})
	ctx := t.Context()
	if err := manager.TestConnection(ctx, "telegram", `{"botToken":"live"}`); err != nil {
		t.Fatal(err)
	}
	err := manager.TestConnection(ctx, "telegram", `{"botToken":"private-token"}`)
	if err == nil || strings.Contains(err.Error(), "private-token") {
		t.Fatalf("unsanitized probe result: %v", err)
	}
	for _, platform := range []string{"discord", "unknown"} {
		if err := manager.TestConnection(ctx, platform, `{"botToken":"live"}`); err == nil {
			t.Fatalf("unexpected success for %s", platform)
		}
	}
	if len(manager.Statuses()) != 0 {
		t.Fatal("draft test changed live statuses")
	}
}
