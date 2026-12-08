package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"slimebot/internal/domain"
	"slimebot/internal/platforms"
	"slimebot/internal/repositories"
	configsvc "slimebot/internal/services/config"

	"github.com/go-chi/chi/v5"
)

type messagePlatformTestAdapter struct{ raw string }

func (a messagePlatformTestAdapter) Platform() string            { return "telegram" }
func (a messagePlatformTestAdapter) Start(context.Context) error { return nil }
func (a messagePlatformTestAdapter) Stop(context.Context) error  { return nil }
func (a messagePlatformTestAdapter) TestConnection(context.Context) error {
	if platforms.ParseTelegramBotToken(a.raw) != "server-secret" {
		return errors.New("probe failure, raw config: " + a.raw)
	}
	return nil
}

func TestMessagePlatformConfigAPI(t *testing.T) {
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "platform_config_api"))
	manager := platforms.NewManager(repo, platforms.AdapterDeps{})
	if err := manager.Register("telegram", func(raw string, _ platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
		return messagePlatformTestAdapter{raw: raw}, nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := manager.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer manager.StopAll(ctx)
	h := &HTTPController{platforms: configsvc.NewMessagePlatformConfigService(repo), platformManager: manager}
	r := chi.NewRouter()
	route := func(handler func(WebContext)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { handler(NewChiContext(w, r)) }
	}
	r.Get("/catalog", route(h.ListMessagePlatformCatalog))
	r.Get("/configs", route(h.ListMessagePlatformConfigs))
	r.Post("/configs", route(h.CreateMessagePlatformConfig))
	r.Post("/test", route(h.TestMessagePlatformConnection))
	r.Get("/configs/{id}/recent-chats", route(h.ListMessagePlatformRecentChats))
	r.Put("/configs/{id}", route(h.UpdateMessagePlatformConfig))
	r.Delete("/configs/{id}", route(h.DeleteMessagePlatformConfig))

	request := func(method, path string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(payload)))
		if w.Code != want {
			t.Fatalf("%s %s = %d: %s", method, path, w.Code, w.Body)
		}
		return w
	}
	decode := func(w *httptest.ResponseRecorder, target any) {
		t.Helper()
		if err := json.Unmarshal(w.Body.Bytes(), target); err != nil {
			t.Fatal(err)
		}
	}
	var catalog []platforms.PlatformSpec
	decode(request("GET", "/catalog", nil, 200), &catalog)
	if len(catalog) != 26 {
		t.Fatalf("catalog length = %d", len(catalog))
	}
	if list := request("GET", "/configs", nil, 200).Body.String(); strings.TrimSpace(list) != "[]" {
		t.Fatalf("empty list = %s", list)
	}
	request("POST", "/configs", messagePlatformConfigRequest{Platform: "custom", DisplayName: "Custom", AuthConfigJSON: `{}`}, 400)

	telegramRequest := messagePlatformConfigRequest{Platform: "telegram", DisplayName: "Telegram", AuthConfigJSON: `{"botToken":"server-secret"}`}
	var telegram domain.MessagePlatformConfig
	decode(request("POST", "/configs", telegramRequest, 200), &telegram)
	if telegram.IsEnabled || telegram.Status == nil || telegram.Status.State != platforms.PlatformDisabled ||
		telegram.AuthConfigJSON != `{"botToken":""}` || !reflect.DeepEqual(telegram.ConfiguredSecrets, []string{"botToken"}) {
		t.Fatalf("create response = %+v", telegram)
	}
	stored, err := repo.GetMessagePlatformConfigByID(ctx, telegram.ID)
	if err != nil || stored.IsEnabled || platforms.ParseTelegramBotToken(stored.AuthConfigJSON) != "server-secret" {
		t.Fatalf("create did not persist disabled config or original secret: %+v, %v", stored, err)
	}
	entry, err := repo.CreatePlatformSession(ctx, "telegram-conversation", "telegram", "Recent room")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdatePlatformSessionRoute(ctx, entry.SessionID, domain.ScheduledTaskDeliveryOrigin{Platform: "telegram", ConfigID: telegram.ID, ChatID: "-123"}); err != nil {
		t.Fatal(err)
	}
	var chats []domain.DeliverablePlatformChat
	decode(request("GET", "/configs/"+telegram.ID+"/recent-chats", nil, 200), &chats)
	if len(chats) != 1 || chats[0].ChatID != "-123" || chats[0].Name != "Recent room" {
		t.Fatalf("recent chats for disabled config = %+v", chats)
	}
	telegramRequest.IsEnabled = true
	telegramRequest.AuthConfigJSON = telegram.AuthConfigJSON
	request("PUT", "/configs/"+telegram.ID, telegramRequest, 204)
	for deadline := time.Now().Add(time.Second); manager.Statuses()["telegram"].State != platforms.PlatformConnected; {
		if time.Now().After(deadline) {
			t.Fatalf("Telegram did not start: %+v", manager.Statuses())
		}
		time.Sleep(time.Millisecond)
	}
	var listed []domain.MessagePlatformConfig
	decode(request("GET", "/configs", nil, 200), &listed)
	if len(listed) != 1 || listed[0].Status == nil || listed[0].Status.State != platforms.PlatformConnected ||
		listed[0].Status.ConnectedAt == nil || listed[0].AuthConfigJSON != telegram.AuthConfigJSON {
		t.Fatalf("list response = %+v", listed)
	}
	var probe platformConnectionResult
	decode(request("POST", "/test", map[string]any{"id": telegram.ID, "platform": "telegram", "authConfigJson": telegram.AuthConfigJSON}, 200), &probe)
	if !probe.OK || probe.LatencyMS < 0 {
		t.Fatalf("saved probe = %+v", probe)
	}
	decode(request("POST", "/test", map[string]any{"platform": "telegram", "authConfigJson": `{"botToken":"draft-secret"}`}, 200), &probe)
	if probe.OK || strings.Contains(probe.Message, "draft-secret") {
		t.Fatalf("draft probe = %+v", probe)
	}
	request("POST", "/test", map[string]any{"id": telegram.ID, "platform": "discord"}, 400)
	telegramRequest.ClearSecrets = []string{"botToken"}
	request("PUT", "/configs/"+telegram.ID, telegramRequest, 400)

	feishuRequest := messagePlatformConfigRequest{Platform: "feishu", DisplayName: "飞书", AuthConfigJSON: `{"appId":"id","appSecret":"app-private","encryptKey":"old-key","verificationToken":"keep"}`}
	var feishu domain.MessagePlatformConfig
	decode(request("POST", "/configs", feishuRequest, 200), &feishu)
	feishuRequest.AuthConfigJSON = `{"appId":"id","appSecret":"","encryptKey":"new-key"}`
	feishuRequest.ClearSecrets = []string{"verificationToken"}
	request("PUT", "/configs/"+feishu.ID, feishuRequest, 204)
	savedFeishu, err := repo.GetMessagePlatformConfigByID(ctx, feishu.ID)
	if err != nil || savedFeishu.AuthConfigJSON != `{"appId":"id","appSecret":"app-private","encryptKey":"new-key","verificationToken":""}` {
		t.Fatalf("merged config = %+v, %v", savedFeishu, err)
	}
	request("DELETE", "/configs/"+telegram.ID, nil, 204)
	if _, ok := manager.Statuses()["telegram"]; ok {
		t.Fatal("Telegram was not retired on delete")
	}
	request("PUT", "/configs/"+telegram.ID, telegramRequest, 404)
}
