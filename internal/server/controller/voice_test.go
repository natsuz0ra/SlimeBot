package controller_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"slimebot/internal/configstore"
	"slimebot/internal/server/controller"
	"slimebot/internal/server/router"
	"slimebot/internal/server/ws"
	"slimebot/internal/services/voice"
)

func TestVoiceHTTPRoutesAreLocalOnly(t *testing.T) {
	store, err := configstore.Open(filepath.Join(t.TempDir(), "config.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	const token = "test-voice-token"
	h := &controller.HTTPController{}
	h.SetVoiceService(voice.New(store))
	handler := router.New(h, ws.NewController(nil, nil), nil, router.RouterConfig{Headless: true, CLIToken: token})
	request := func(method, route, body string, authorized bool, code int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/voice/"+route, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", "application/json")
		if authorized {
			req.Header.Set("X-CLI-Token", token)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != code {
			t.Fatalf("%s %s status = %d, want %d; body: %s", method, route, res.Code, code, res.Body)
		}
		return res
	}

	request(http.MethodGet, "status", "", false, http.StatusUnauthorized)
	request(http.MethodPut, "settings", "", false, http.StatusUnauthorized)
	initial := request(http.MethodGet, "status", "", true, http.StatusOK)
	var status voice.Status
	if err := json.Unmarshal(initial.Body.Bytes(), &status); err != nil || !status.Enabled || status.Configured || status.Provider != "local" {
		t.Fatalf("initial status = %s, %v", initial.Body, err)
	}
	request(http.MethodPut, "settings", `{"provider":"openai"}`, true, http.StatusBadRequest)
	request(http.MethodPut, "settings", `{"enabled":false,"unknown":"`+strings.Repeat("x", 768<<10)+`"}`, true, http.StatusBadRequest)
	saved := request(http.MethodPut, "settings", `{"provider":"local","model":"moonshine-tiny","language":"zh"}`, true, http.StatusOK)
	if err := json.Unmarshal(saved.Body.Bytes(), &status); err != nil || !status.Configured || status.EffectiveModel != "moonshine-tiny" {
		t.Fatalf("updated status = %s, %v", saved.Body, err)
	}
	request(http.MethodPost, "transcribe", `{}`, true, http.StatusNotFound)
	request(http.MethodGet, "models", "", true, http.StatusNotFound)

	store.SetSetting(t.Context(), "voice_options", `{"microphoneId":"","gesture":"both","filterSilence":true,"preview":true,"translate":false,"removeFillers":false,"vocabulary":[{"term":"SlimeBot","alias":"slime bot"}],"prompt":"","acceleration":"auto","idle":"5min","cleanupEnabled":false,"cleanupModel":"","cleanupInstructions":"","correctionCue":""}`)
	status = voice.Status{}
	current := request(http.MethodGet, "status", "", true, http.StatusOK)
	if err := json.Unmarshal(current.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	finalized := request(http.MethodPost, "finalize", `{"revision":`+strconvQuote(status.Revision)+`,"text":"hello slime bot"}`, true, http.StatusOK)
	if body, _ := io.ReadAll(finalized.Body); !strings.Contains(string(body), "hello SlimeBot") {
		t.Fatalf("finalized text = %s", body)
	}
}

func strconvQuote(value string) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}
