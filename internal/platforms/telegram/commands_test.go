package telegram

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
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
		registered = append(registered, input.Scope.Type+":"+input.Language)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Header: make(http.Header)}, nil
	})}}}
	w.registerCommandMenus(t.Context())
	if got := strings.Join(registered, ","); got != "default:,default:zh,all_private_chats:,all_private_chats:zh,all_group_chats:,all_group_chats:zh" {
		t.Fatalf("registered scopes: %s", got)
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
