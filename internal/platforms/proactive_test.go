package platforms

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"slimebot/internal/domain"
)

type proactiveTestAdapter struct {
	*testPlatformAdapter
	AdapterSender
}

type proactiveTestSource struct {
	testConfigSource
	recent []domain.PlatformSessionEntry
}

func (s *proactiveTestSource) ListRecentPlatformChats(context.Context, int) ([]domain.PlatformSessionEntry, error) {
	return s.recent, nil
}

func TestManagerSendProactive(t *testing.T) {
	ctx := t.Context()
	source := &testConfigSource{configs: []domain.MessagePlatformConfig{
		{ID: "bot", Platform: "telegram", IsEnabled: true, AuthConfigJSON: `{"botToken":"private","homeChannel":"-100"}`},
		{Platform: "qqbot", IsEnabled: true, AuthConfigJSON: `{"appId":"app","clientSecret":"private"}`},
		{Platform: "discord", IsEnabled: false, AuthConfigJSON: `{}`},
	}}
	manager := NewManager(source, AdapterDeps{})
	type message struct {
		chat, text string
		meta       map[string]string
	}
	var messages []message
	var failure error
	var failOn int
	for _, platform := range []string{"telegram", "qqbot"} {
		registerTestAdapter(t, manager, platform, func(string, AdapterDeps) (RuntimeAdapter, error) {
			return &proactiveTestAdapter{
				testPlatformAdapter: &testPlatformAdapter{id: platform, start: func(context.Context) error { return nil }, stop: func(context.Context) error { return nil }},
				AdapterSender: AdapterSender{Send: func(_ context.Context, chat, text string, meta map[string]string) error {
					messages = append(messages, message{chat, text, maps.Clone(meta)})
					if len(messages) == failOn {
						return failure
					}
					return nil
				}},
			}, nil
		})
	}
	if err := manager.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.StopAll(context.Background()) })
	awaitPlatformState(t, manager, "telegram", PlatformConnected)
	awaitPlatformState(t, manager, "qqbot", PlatformConnected)

	spec, _ := LookupPlatformSpec("telegram")
	first := strings.Repeat("汉", spec.MaxMessageLen+1)
	req := ProactiveSendRequest{Platform: "telegram", ConfigID: "bot", ThreadID: "9", Metadata: map[string]string{"other": "kept"}, Text: first + "\n<!-- PLAN_START -->\nsecond"}
	target, err := manager.SendProactive(ctx, req)
	if err != nil || target != "telegram:-100" || len(messages) != 3 {
		t.Fatalf("home send = %q, %v, %d chunks", target, err, len(messages))
	}
	if messages[0].text+messages[1].text != first || messages[2].text != "second" {
		t.Fatal("marker removal or chunking changed the message")
	}
	for _, sent := range messages {
		if sent.chat != "-100" || sent.meta["message_thread_id"] != "9" || sent.meta["other"] != "kept" || utf8.RuneCountInString(sent.text) > spec.MaxMessageLen {
			t.Fatalf("invalid chunk route, metadata, or length: %q, %v, %d", sent.chat, sent.meta, utf8.RuneCountInString(sent.text))
		}
	}
	if _, mutated := req.Metadata["message_thread_id"]; mutated {
		t.Fatal("request metadata was mutated")
	}
	target, err = manager.SendProactive(ctx, ProactiveSendRequest{Platform: "qqbot", ChatID: "c2c:peer:with:colon", Text: "hi"})
	if err != nil || target != "qqbot:c2c:peer:with:colon" || messages[len(messages)-1].chat != "c2c:peer:with:colon" {
		t.Fatalf("explicit destination = %q, %v", target, err)
	}

	for _, tc := range []struct {
		req  ProactiveSendRequest
		want string
	}{
		{ProactiveSendRequest{Platform: "discord"}, "disabled"},
		{ProactiveSendRequest{Platform: "qqbot"}, "no homeChannel"},
		{ProactiveSendRequest{Platform: "telegram", ConfigID: "old"}, "original configuration"},
		{ProactiveSendRequest{Platform: "telegram", ThreadID: "invalid"}, "topic ID"},
	} {
		if _, err := manager.SendProactive(ctx, tc.req); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("delivery %+v: %v", tc.req, err)
		}
	}
	for _, tc := range []struct {
		err       error
		failOn    int
		transient bool
		message   string
	}{
		{PlatformHTTPError(http.StatusTooManyRequests), 1, true, "Too Many Requests"},
		{ErrPlatformUnreachable, 1, true, "Unable to reach"},
		{PlatformHTTPError(http.StatusBadGateway), 2, false, "Only part"},
		{errors.New("bot token in raw response"), 1, false, "Message platform delivery failed."},
	} {
		messages, failure, failOn = nil, tc.err, tc.failOn
		target, err := manager.SendProactive(ctx, req)
		var got ProactiveSendError
		if target != "telegram:-100" || !errors.As(err, &got) || got.Transient != tc.transient || !strings.Contains(got.Message, tc.message) || strings.Contains(got.Message, "bot token") {
			t.Fatalf("failure = %q, %+v", target, err)
		}
	}
	messages, failure, failOn = nil, nil, 0
	source.configs[0].AuthConfigJSON = `{"botToken":"private","homeChannel":"-200"}`
	if err := manager.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if target, err := manager.SendProactive(ctx, req); err != nil || target != "telegram:-200" || len(messages) != 3 || messages[0].chat != "-200" {
		t.Fatalf("updated home send = %q, %v, %d chunks", target, err, len(messages))
	}
	if err := manager.StopAll(ctx); err != nil {
		t.Fatal(err)
	}
	if target, err := manager.SendProactive(ctx, req); target != "telegram:-200" || err == nil || !strings.Contains(err.Error(), "disconnected") {
		t.Fatalf("stopped platform = %q, %v", target, err)
	}
}

func TestManagerListDeliverableTargets(t *testing.T) {
	source := &proactiveTestSource{
		testConfigSource: testConfigSource{configs: []domain.MessagePlatformConfig{
			{ID: "new", Platform: "telegram", IsEnabled: true, AuthConfigJSON: `{"botToken":"private","homeChannel":"secret-chat"}`},
			{ID: "ding", Platform: "dingtalk", IsEnabled: true, AuthConfigJSON: `{"clientSecret":"private"}`},
			{ID: "off", Platform: "slack", AuthConfigJSON: `{}`},
		}},
		recent: []domain.PlatformSessionEntry{
			{PlatformSession: domain.PlatformSession{Platform: "telegram", ConfigID: "new", ChatID: "room", ThreadID: "thread"}, Name: "Room"},
			{PlatformSession: domain.PlatformSession{Platform: "telegram", ConfigID: "old", ChatID: "old-chat"}},
			{PlatformSession: domain.PlatformSession{Platform: "slack", ConfigID: "off", ChatID: "hidden-chat"}},
		},
	}
	manager := NewManager(source, AdapterDeps{})
	targets, err := manager.ListDeliverableTargets(t.Context())
	if err != nil || len(targets) != 2 {
		t.Fatalf("targets = %+v, %v", targets, err)
	}
	ding, telegram := targets[0], targets[1]
	if ding.Platform != "dingtalk" || ding.ProactivePushMode != "webhook_fallback" || ding.HasHomeChannel || len(ding.RecentChats) != 0 {
		t.Fatalf("DingTalk target = %+v", ding)
	}
	if telegram.Status.State != PlatformStopped || telegram.ProactivePushMode != "native" || !telegram.HasHomeChannel || len(telegram.RecentChats) != 1 || telegram.RecentChats[0].ThreadID != "thread" {
		t.Fatalf("Telegram target = %+v", telegram)
	}
	raw, err := json.Marshal(targets)
	if err != nil || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "secret-chat") {
		t.Fatalf("unsafe target catalog: %s, %v", raw, err)
	}
}
