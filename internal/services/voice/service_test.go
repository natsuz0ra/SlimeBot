package voice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
	"slimebot/internal/runtime"
)

type testStore map[string]string

func (s testStore) GetSetting(_ context.Context, key string) (string, error) { return s[key], nil }
func (s testStore) SetSetting(_ context.Context, key, value string) error {
	s[key] = value
	return nil
}

type testModels []domain.LLMConfig

func (m testModels) ListLLMConfigs(context.Context) ([]domain.LLMConfig, error) { return m, nil }

func TestVoiceSettingsPersistAndMaskKey(t *testing.T) {
	store := testStore{}
	service := New(store, nil)
	status, err := service.Status(t.Context())
	if err != nil || !status.Enabled || status.Provider != "auto" || status.Configured || status.Language != "auto" {
		t.Fatalf("default settings = %+v, %v", status, err)
	}
	key, baseURL, model, language, provider := "sk-private-1234", "https://speech.example/v1?tenant=masked", "custom/model", "zh", "openai"
	if err := service.UpdateSettings(t.Context(), UpdateInput{
		Provider: &provider, BaseURL: &baseURL, APIKey: &key, Model: &model, Language: &language,
	}); err != nil {
		t.Fatal(err)
	}
	service = New(store, nil)
	status, err = service.Status(t.Context())
	if err != nil || !status.Configured || !status.HasAPIKey || status.APIKeyPreview != "sk-...1234" ||
		status.EffectiveBaseURL != "https://speech.example/v1" || status.EffectiveModel != model || status.Language != language {
		t.Fatalf("saved status = %+v, %v", status, err)
	}
	raw, _ := json.Marshal(status)
	if strings.Contains(string(raw), key) || strings.Contains(string(raw), "tenant") || store[keyBaseURL] != baseURL {
		t.Fatal("status exposed credentials or modified the stored URL")
	}
	empty := ""
	if err := service.UpdateSettings(t.Context(), UpdateInput{APIKey: &empty}); err != nil || store[keyAPIKey] != key {
		t.Fatal("blank API key should preserve the old value", err)
	}
	if err := service.UpdateSettings(t.Context(), UpdateInput{ClearAPIKey: true}); err != nil || store[keyAPIKey] != "" {
		t.Fatal("explicit clear should remove the key", err)
	}
}

func TestVoiceSettingsValidateBeforeWriting(t *testing.T) {
	enabled := false
	provider, baseURL, model, language := "invalid", "https://speech.example/v1\n", strings.Repeat("m", 129), strings.Repeat("l", 17)
	nonHTTP := "file:///tmp/voice"
	for _, input := range []UpdateInput{
		{Enabled: &enabled, Provider: &provider}, {Enabled: &enabled, BaseURL: &baseURL},
		{Enabled: &enabled, BaseURL: &nonHTTP}, {Enabled: &enabled, Model: &model},
		{Enabled: &enabled, Language: &language},
	} {
		store := testStore{}
		if err := New(store, nil).UpdateSettings(t.Context(), input); !errors.Is(err, apperrors.ErrInvalidInput) || len(store) != 0 {
			t.Fatalf("invalid update should not write settings, got %v, %v", err, store)
		}
	}
}

func TestVoiceResolveProviders(t *testing.T) {
	models := testModels{
		{Provider: "anthropic", BaseURL: "https://anthropic.example", APIKey: "not-compatible"},
		{Provider: "openai", BaseURL: "https://unavailable.example/v1"},
		{Provider: "openai_responses", BaseURL: "https://compatible.example/v1/responses", APIKey: "saved-key", Model: "chat-only"},
	}
	for _, tc := range []struct {
		name, provider, baseURL, key, wantURL, wantProvider string
		models                                              testModels
	}{
		{"reuse compatible", "auto", "", "", "https://compatible.example/v1", "openai", models},
		{"local", "auto", "", "", "http://127.0.0.1:9000/v1", "openai", testModels{{Provider: "openai", BaseURL: "http://127.0.0.1:9000/v1"}}},
		{"custom URL wins", "auto", "http://localhost:8080", "", "http://localhost:8080", "openai", models},
		{"custom key wins", "auto", "", "custom-key", defaultBaseURL, "openai", models},
		{"browser", "browser", "http://localhost:8080", "custom-key", "", "browser", models},
		{"explicit openai can reuse settings", "openai", "", "", "https://compatible.example/v1", "openai", models},
		{"explicit openai needs config", "openai", "", "", "", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(testStore{keyProvider: tc.provider, keyBaseURL: tc.baseURL, keyAPIKey: tc.key}, tc.models)
			status, err := s.Status(t.Context())
			if err != nil || status.EffectiveBaseURL != tc.wantURL || status.EffectiveProvider != tc.wantProvider ||
				status.Configured != (tc.wantProvider != "") || (tc.wantProvider == "openai" && status.EffectiveModel != defaultModel) {
				t.Fatalf("unexpected status: %+v, %v", status, err)
			}
		})
	}
}

func TestTranscribeMultipart(t *testing.T) {
	for _, tc := range []struct {
		name, baseSuffix, key, mediaType, filename, wantFilename, language, wantLanguage string
		plain                                                                            bool
	}{
		{"append endpoint", "/v1/", "sk-example", "audio/webm;codecs=opus", "voice", "voice.webm", "zh", "zh", false},
		{"keep full endpoint", "/v1/audio/transcriptions/", "", "audio/mp4", "", "recording.mp4", "auto", "", true},
		{"use configured language", "/v1", "", "audio/wav", "音声.wav", "音声.wav", "", "ja", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				wantAuth := ""
				if tc.key != "" {
					wantAuth = "Bearer " + tc.key
				}
				if r.Method != http.MethodPost || r.URL.Path != "/v1/audio/transcriptions" || r.Header.Get("Authorization") != wantAuth {
					t.Error("wrong upstream request method, path or authorization")
				}
				file, header, err := r.FormFile("file")
				if err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				defer file.Close()
				audio, err := io.ReadAll(file)
				if err != nil || string(audio) != "audio fixture" || header.Filename != tc.wantFilename ||
					header.Header.Get("Content-Type") != strings.Split(tc.mediaType, ";")[0] {
					t.Errorf("unexpected file: %+v, %v", header, err)
				}
				if r.FormValue("model") != "asr-demo" || r.FormValue("language") != tc.wantLanguage {
					t.Errorf("unexpected form fields: %v", r.PostForm)
				}
				if tc.plain {
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
					_, _ = io.WriteString(w, "  transcribed text\n")
				} else {
					_, _ = io.WriteString(w, `{"text":"  transcribed text  "}`)
				}
			}))
			defer upstream.Close()
			s := NewWithClientFactory(testStore{
				keyBaseURL: upstream.URL + tc.baseSuffix, keyProvider: "openai", keyModel: "asr-demo", keyLanguage: "ja", keyAPIKey: tc.key,
			}, nil, upstream.Client)
			result, err := s.Transcribe(t.Context(), TranscribeInput{
				Filename: tc.filename, ContentType: tc.mediaType, Audio: []byte("audio fixture"), Language: tc.language,
			})
			if err != nil || result != (TranscribeResult{"transcribed text", "openai", "asr-demo"}) {
				t.Fatalf("unexpected result: %+v, %v", result, err)
			}
		})
	}
}

func TestTranscribeErrors(t *testing.T) {
	for _, tc := range []struct {
		settings testStore
		audio    []byte
		want     error
	}{
		{testStore{}, []byte("audio"), ErrVoiceNotConfigured},
		{testStore{keyEnabled: "false"}, []byte("audio"), ErrVoiceDisabled},
		{testStore{keyProvider: "browser"}, []byte("audio"), ErrBrowserProviderOnly},
		{testStore{}, make([]byte, MaxAudioBytes+1), ErrAudioTooLarge},
		{testStore{}, nil, ErrEmptyAudio},
	} {
		t.Run(tc.want.Error(), func(t *testing.T) {
			_, err := New(tc.settings, nil).Transcribe(t.Context(), TranscribeInput{Audio: tc.audio})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}

	const key = "sk-fixture-do-not-expose"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{
			"message": fmt.Sprintf("Invalid key %s\n%s", key, strings.Repeat("音", 400)),
		}})
	}))
	defer upstream.Close()
	s := New(testStore{}, testModels{{Provider: "openai", BaseURL: upstream.URL, APIKey: key}})
	_, err := s.Transcribe(t.Context(), TranscribeInput{Audio: []byte("audio")})
	if !errors.Is(err, ErrUpstream) || !strings.Contains(err.Error(), "HTTP 401") ||
		!strings.Contains(err.Error(), "Invalid key [redacted]") || strings.ContainsAny(err.Error(), "\n\r") ||
		strings.Contains(err.Error(), key) || !strings.HasSuffix(err.Error(), "…") {
		t.Fatalf("unexpected upstream error: %v", err)
	}
}

func TestTranscribeUsesApplicationProxy(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "speech.example" || r.URL.Path != "/v1/audio/transcriptions" {
			t.Errorf("unexpected proxy destination: %s", r.URL)
		}
		_, _ = io.WriteString(w, `{"text":"via proxy"}`)
	}))
	defer proxy.Close()
	if err := runtime.SetProxyURL(proxy.URL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.SetProxyURL("") })
	s := New(testStore{keyBaseURL: "http://speech.example/v1"}, nil)
	result, err := s.Transcribe(t.Context(), TranscribeInput{Audio: []byte("audio")})
	if err != nil || result.Text != "via proxy" {
		t.Fatalf("proxy transcription = %+v, %v", result, err)
	}
}
