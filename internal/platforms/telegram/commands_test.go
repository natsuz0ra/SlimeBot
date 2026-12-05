package telegram

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"slimebot/internal/platforms"
)

func TestTelegramCommandMenuRegistration(t *testing.T) {
	var registered []string
	w := &Worker{adapter: &Adapter{token: "mock-bot", http: &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(req.URL.Path, "/setMyCommands") {
			t.Errorf("unexpected Bot API path: %s", req.URL.Path)
		}
		var input struct {
			Scope    struct{ Type string }
			Language string `json:"language_code"`
			Commands []struct{ Command, Description string }
		}
		if err := json.NewDecoder(req.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		if len(input.Commands) < 2 || input.Commands[0].Command != "help" || input.Language == "zh" && input.Commands[0].Description != "查看可用指令" {
			t.Errorf("wrong command list: %+v", input)
		}
		for _, name := range []string{"title", "usage", "compact", "steer"} {
			found := false
			for _, command := range input.Commands {
				found = found || command.Command == name && command.Description != ""
			}
			if !found {
				t.Errorf("missing %s command for %q", name, input.Language)
			}
		}
		registered = append(registered, input.Scope.Type+":"+input.Language)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Header: make(http.Header)}, nil
	})}}}
	w.registerCommandMenus(t.Context())
	if got := strings.Join(registered, ","); got != "default:,default:zh,all_private_chats:,all_private_chats:zh,all_group_chats:,all_group_chats:zh" {
		t.Fatalf("registered scopes: %s", got)
	}
}

func TestTelegramCommandMenuEditsCallbackAndFallsBackInTopic(t *testing.T) {
	type request struct {
		method  string
		payload struct {
			MessageID int64 `json:"message_id"`
			ThreadID  int64 `json:"message_thread_id"`
			Text      string
			Markup    *struct {
				Buttons [][]map[string]string `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
	}
	var requests []request
	a := &Adapter{token: "mock-bot", http: &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		var got request
		got.method = req.URL.Path[strings.LastIndexByte(req.URL.Path, '/')+1:]
		if err := json.NewDecoder(req.Body).Decode(&got.payload); err != nil {
			t.Error(err)
		}
		requests = append(requests, got)
		status := http.StatusOK
		if got.method == "editMessageText" && got.payload.Text == "Fallback" {
			status = http.StatusBadRequest
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Header: make(http.Header)}, nil
	})}}
	w := &Worker{configID: "bot"}
	callback := w.callbackMessage(&callbackQuery{Message: &message{Chat: chat{ID: -10, Type: "supergroup"}, MessageID: 42, MessageThreadID: 6}})
	buttons := [][]platforms.CommandButton{{{Label: "Next", Data: "cmd:id"}}}
	for _, reply := range []struct {
		text    string
		buttons [][]platforms.CommandButton
	}{{"Next page", buttons}, {"Menu closed.", nil}, {"Fallback", buttons}} {
		if err := a.SendCommandMenu(t.Context(), callback.ChatID, reply.text, reply.buttons, callback.Metadata); err != nil {
			t.Fatal(err)
		}
	}
	if len(requests) != 4 {
		t.Fatalf("got %d requests, want 4", len(requests))
	}
	for _, got := range requests[:3] {
		if got.method != "editMessageText" || got.payload.MessageID != 42 || got.payload.ThreadID != 0 || got.payload.Markup == nil {
			t.Errorf("edit request = %+v", got)
		}
	}
	if markup := requests[0].payload.Markup; markup == nil || len(markup.Buttons) != 1 || markup.Buttons[0][0]["callback_data"] != "cmd:id" {
		t.Fatalf("page markup = %+v", markup)
	}
	if markup := requests[1].payload.Markup; markup == nil || markup.Buttons == nil || len(markup.Buttons) != 0 {
		t.Fatalf("completion markup = %+v", markup)
	}
	if got := requests[3]; got.method != "sendMessage" || got.payload.ThreadID != 6 || got.payload.MessageID != 0 || got.payload.Markup == nil {
		t.Fatalf("fallback request = %+v", got)
	}
}

func TestTelegramCommandAddressRetainsArgumentsAndTopic(t *testing.T) {
	w := &Worker{bot: user{ID: 42, Username: "SlimeBot"}, configID: "config"}
	msg := &message{Chat: chat{ID: -10, Type: "supergroup"}, From: user{ID: 9}, MessageThreadID: 6, Text: "/model@SlimeBot Kimi K3 @backup"}
	inbound, addressed := w.normalizeMessage(msg)
	if !addressed || !inbound.IsMentioned || inbound.Text != "/model Kimi K3 @backup" || inbound.ThreadID != "6" || inbound.ConfigID != "config" {
		t.Fatalf("normalized message: %+v, addressed: %v", inbound, addressed)
	}
	msg.Text = "/model@AnotherBot Kimi K3"
	if _, addressed := w.normalizeMessage(msg); addressed {
		t.Fatal("command for another bot was accepted")
	}
}
