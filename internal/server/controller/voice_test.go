package controller_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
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

func TestVoiceHTTPRoutes(t *testing.T) {
	store, err := configstore.Open(filepath.Join(t.TempDir(), "config.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audio/transcriptions" || r.Header.Get("Authorization") != "Bearer hidden-fixture" ||
			r.FormValue("language") != "en" || r.FormValue("model") != "whisper-1" {
			t.Error("unexpected upstream request")
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		if audio, _ := io.ReadAll(file); string(audio) != "test audio" {
			t.Errorf("unexpected upstream audio: %q", audio)
		}
		_, _ = io.WriteString(w, `{"text":"test transcript"}`)
	}))
	defer upstream.Close()

	const token = "test-voice-token"
	h := &controller.HTTPController{}
	h.SetVoiceService(voice.New(store, store))
	handler := router.New(h, ws.NewController(nil, nil), nil, router.RouterConfig{Headless: true, CLIToken: token})
	request := func(method, route, contentType string, body io.Reader, authorized bool, code int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/voice/"+route, body)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", contentType)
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
	put := func(body string, code int) *httptest.ResponseRecorder {
		t.Helper()
		return request(http.MethodPut, "settings", "application/json", strings.NewReader(body), true, code)
	}
	transcribe := func(audio []byte, language string, code int, errorCode string) *httptest.ResponseRecorder {
		t.Helper()
		body := &bytes.Buffer{}
		form := multipart.NewWriter(body)
		file, err := form.CreateFormFile("file", "example.webm")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write(audio)
		_ = form.WriteField("language", language)
		_ = form.Close()
		res := request(http.MethodPost, "transcribe", form.FormDataContentType(), body, true, code)
		if errorCode != "" {
			var response struct{ Code string }
			if err := json.Unmarshal(res.Body.Bytes(), &response); err != nil || response.Code != errorCode {
				t.Fatalf("error code: want %s, got %s (%v)", errorCode, res.Body, err)
			}
		}
		return res
	}

	request(http.MethodGet, "status", "", nil, false, http.StatusUnauthorized)
	request(http.MethodPut, "settings", "", nil, false, http.StatusUnauthorized)
	request(http.MethodPost, "transcribe", "", nil, false, http.StatusUnauthorized)
	initial := request(http.MethodGet, "status", "", nil, true, http.StatusOK)
	var status voice.Status
	if err := json.Unmarshal(initial.Body.Bytes(), &status); err != nil || !status.Enabled || status.Configured || status.Provider != "auto" {
		t.Fatalf("initial status = %s, %v", initial.Body, err)
	}
	transcribe([]byte("test audio"), "en", http.StatusBadRequest, "voice_not_configured")
	put(`{"provider":"invalid"}`, http.StatusBadRequest)
	put(`{"provider":"browser"}`, http.StatusOK)
	transcribe([]byte("test audio"), "en", http.StatusBadRequest, "voice_browser_only")
	saved := put(`{"provider":"openai","baseUrl":"`+upstream.URL+`","apiKey":"hidden-fixture","language":"zh"}`, http.StatusOK)
	if err := json.Unmarshal(saved.Body.Bytes(), &status); err != nil || !status.Configured || !status.HasAPIKey ||
		status.EffectiveModel != "whisper-1" || strings.Contains(saved.Body.String(), "hidden-fixture") {
		t.Fatalf("updated status = %s, %v", saved.Body, err)
	}
	res := transcribe([]byte("test audio"), "en", http.StatusOK, "")
	var result voice.TranscribeResult
	if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil || result.Text != "test transcript" {
		t.Fatalf("result = %s, %v", res.Body, err)
	}
	put(`{"enabled":false}`, http.StatusOK)
	transcribe([]byte("test audio"), "en", http.StatusForbidden, "voice_disabled")
	transcribe(nil, "en", http.StatusBadRequest, "voice_empty_audio")
	transcribe(make([]byte, voice.MaxAudioBytes+1), "en", http.StatusRequestEntityTooLarge, "audio_too_large")
	transcribe(make([]byte, 26<<20), "en", http.StatusRequestEntityTooLarge, "audio_too_large")
	request(http.MethodPost, "transcribe", "application/json", strings.NewReader("{}"), true, http.StatusBadRequest)
}
