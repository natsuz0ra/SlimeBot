package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
)

const (
	MaxAudioBytes     = 25 << 20
	defaultBaseURL    = "https://api.openai.com/v1"
	defaultModel      = "whisper-1"
	transcriptionPath = "/audio/transcriptions"
	keyEnabled        = "voice_enabled"
	keyProvider       = "voice_provider"
	keyBaseURL        = "voice_base_url"
	keyAPIKey         = "voice_api_key"
	keyModel          = "voice_model"
	keyLanguage       = "voice_language"
)

var (
	ErrVoiceNotConfigured  = errors.New("Voice input needs an OpenAI-compatible transcription endpoint.")
	ErrVoiceDisabled       = errors.New("Voice input is disabled.")
	ErrBrowserProviderOnly = errors.New("Voice input is configured to use browser speech recognition.")
	ErrAudioTooLarge       = errors.New("Audio exceeds the 25 MiB limit.")
	ErrEmptyAudio          = errors.New("An audio file is required.")
	ErrUpstream            = errors.New("Voice transcription failed.")
	settingKeys            = []string{keyEnabled, keyProvider, keyBaseURL, keyAPIKey, keyModel, keyLanguage}
)

type LLMConfigLister interface {
	ListLLMConfigs(context.Context) ([]domain.LLMConfig, error)
}

type Status struct {
	Enabled           bool   `json:"enabled"`
	Provider          string `json:"provider"`
	BaseURL           string `json:"baseUrl"`
	HasAPIKey         bool   `json:"hasApiKey"`
	APIKeyPreview     string `json:"apiKeyPreview"`
	Model             string `json:"model"`
	Language          string `json:"language"`
	EffectiveProvider string `json:"effectiveProvider"`
	EffectiveBaseURL  string `json:"effectiveBaseUrl"`
	EffectiveModel    string `json:"effectiveModel"`
	Configured        bool   `json:"configured"`
}

type UpdateInput struct {
	Enabled     *bool   `json:"enabled"`
	Provider    *string `json:"provider"`
	BaseURL     *string `json:"baseUrl"`
	APIKey      *string `json:"apiKey"`
	ClearAPIKey bool    `json:"clearApiKey"`
	Model       *string `json:"model"`
	Language    *string `json:"language"`
}

type TranscribeInput struct {
	Filename    string
	ContentType string
	Audio       []byte
	Language    string
}

type TranscribeResult struct {
	Text     string `json:"text"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

type Service struct {
	store  domain.SettingsStore
	models LLMConfigLister
	client func() *http.Client
	mu     sync.Mutex
}

type settings struct {
	enabled                                    bool
	provider, baseURL, apiKey, model, language string
}

type endpoint struct {
	baseURL  *url.URL
	apiKey   string
	model    string
	language string
}

type batchSettingsStore interface {
	GetSettings(context.Context, []string) (map[string]string, error)
	SetSettings(context.Context, map[string]string) error
}

func New(store domain.SettingsStore, models LLMConfigLister) *Service {
	return NewWithClientFactory(store, models, nil)
}

func NewWithClientFactory(store domain.SettingsStore, models LLMConfigLister, factory func() *http.Client) *Service {
	if factory == nil {
		// The default transport uses SlimeBot's live proxy policy.
		factory = func() *http.Client { return &http.Client{Timeout: 60 * time.Second} }
	}
	return &Service{store: store, models: models, client: factory}
}

func (s *Service) loadSettings(ctx context.Context) (settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var values map[string]string
	if store, ok := s.store.(batchSettingsStore); ok {
		var err error
		values, err = store.GetSettings(ctx, settingKeys)
		if err != nil {
			return settings{}, err
		}
	} else {
		values = make(map[string]string, len(settingKeys))
		for _, key := range settingKeys {
			value, err := s.store.GetSetting(ctx, key)
			if err != nil {
				return settings{}, err
			}
			values[key] = value
		}
	}
	cfg := settings{
		enabled: true, provider: "auto", language: "auto",
		baseURL: strings.TrimSpace(values[keyBaseURL]),
		apiKey:  strings.TrimSpace(values[keyAPIKey]),
		model:   strings.TrimSpace(values[keyModel]),
	}
	if enabled, err := strconv.ParseBool(values[keyEnabled]); err == nil {
		cfg.enabled = enabled
	}
	switch values[keyProvider] {
	case "browser", "openai":
		cfg.provider = values[keyProvider]
	}
	if language := strings.TrimSpace(values[keyLanguage]); language != "" {
		cfg.language = language
	}
	return cfg, nil
}

func (s *Service) Status(ctx context.Context) (Status, error) {
	cfg, err := s.loadSettings(ctx)
	if err != nil {
		return Status{}, err
	}
	baseURL, _ := parseBaseURL(cfg.baseURL)
	status := Status{
		Enabled: cfg.enabled, Provider: cfg.provider, BaseURL: safeURL(baseURL, cfg.apiKey),
		HasAPIKey: cfg.apiKey != "", APIKeyPreview: maskAPIKey(cfg.apiKey),
		Model: cfg.model, Language: cfg.language,
	}
	if cfg.provider == "browser" {
		status.Configured, status.EffectiveProvider = true, "browser"
		return status, nil
	}
	dest, err := s.resolve(ctx, cfg)
	if dest.baseURL != nil {
		status.Configured, status.EffectiveProvider = true, "openai"
		status.EffectiveBaseURL, status.EffectiveModel = safeURL(dest.baseURL, dest.apiKey), dest.model
	}
	return status, err
}

func (s *Service) UpdateSettings(ctx context.Context, input UpdateInput) error {
	values := make(map[string]string)
	if input.Enabled != nil {
		values[keyEnabled] = strconv.FormatBool(*input.Enabled)
	}
	for _, field := range []struct {
		key, name string
		value     *string
		max       int
	}{
		{keyProvider, "provider", input.Provider, 16},
		{keyBaseURL, "base URL", input.BaseURL, 2048},
		{keyAPIKey, "API key", input.APIKey, 2048},
		{keyModel, "model", input.Model, 128},
		{keyLanguage, "language", input.Language, 16},
	} {
		if field.value == nil || (field.key == keyAPIKey && input.ClearAPIKey) {
			continue
		}
		value := strings.TrimSpace(*field.value)
		if !validField(*field.value, field.max) {
			return fmt.Errorf("%w: invalid voice %s", apperrors.ErrInvalidInput, field.name)
		}
		values[field.key] = value
	}
	if provider, ok := values[keyProvider]; ok && provider != "auto" && provider != "openai" && provider != "browser" {
		return fmt.Errorf("%w: invalid voice provider", apperrors.ErrInvalidInput)
	}
	if baseURL := values[keyBaseURL]; baseURL != "" {
		if _, err := parseBaseURL(baseURL); err != nil {
			return err
		}
	}
	if input.ClearAPIKey {
		values[keyAPIKey] = ""
	} else if values[keyAPIKey] == "" {
		delete(values, keyAPIKey)
	}
	if len(values) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if store, ok := s.store.(batchSettingsStore); ok {
		return store.SetSettings(ctx, values)
	}
	for _, key := range settingKeys {
		if value, ok := values[key]; ok {
			if err := s.store.SetSetting(ctx, key, value); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) resolve(ctx context.Context, cfg settings) (endpoint, error) {
	dest := endpoint{language: cfg.language, model: cfg.model}
	if dest.model == "" {
		dest.model = defaultModel
	}
	if cfg.baseURL != "" || cfg.apiKey != "" {
		baseURL := cfg.baseURL
		if baseURL == "" {
			baseURL = defaultBaseURL
		}
		dest.baseURL, _ = parseBaseURL(baseURL)
		dest.apiKey = cfg.apiKey
		return dest, nil
	}
	if s.models == nil {
		return dest, nil
	}
	configs, err := s.models.ListLLMConfigs(ctx)
	if err != nil {
		return endpoint{}, err
	}
	for _, model := range configs {
		switch strings.ToLower(strings.TrimSpace(model.Provider)) {
		case "", "openai", "openai_responses", "openai-responses", "openai_compatible", "openai-compatible":
		default:
			continue
		}
		key, baseURL := strings.TrimSpace(model.APIKey), strings.TrimSpace(model.BaseURL)
		if !validField(key, 2048) {
			continue
		}
		if baseURL == "" && key != "" {
			baseURL = defaultBaseURL
		}
		parsed, err := parseBaseURL(baseURL)
		if err != nil || (key == "" && !isLocalHost(parsed.Hostname())) {
			continue
		}
		for _, suffix := range []string{"/chat/completions", "/responses"} {
			if strings.HasSuffix(strings.TrimRight(parsed.Path, "/"), suffix) {
				parsed.Path = strings.TrimSuffix(strings.TrimRight(parsed.Path, "/"), suffix)
				parsed.RawPath = ""
				break
			}
		}
		dest.baseURL, dest.apiKey = parsed, key
		break
	}
	return dest, nil
}

func (s *Service) Transcribe(ctx context.Context, input TranscribeInput) (TranscribeResult, error) {
	switch {
	case len(input.Audio) == 0:
		return TranscribeResult{}, ErrEmptyAudio
	case len(input.Audio) > MaxAudioBytes:
		return TranscribeResult{}, ErrAudioTooLarge
	case !validField(input.Language, 16):
		return TranscribeResult{}, fmt.Errorf("%w: invalid voice language", apperrors.ErrInvalidInput)
	}
	cfg, err := s.loadSettings(ctx)
	if err != nil {
		return TranscribeResult{}, err
	}
	if !cfg.enabled {
		return TranscribeResult{}, ErrVoiceDisabled
	}
	if cfg.provider == "browser" {
		return TranscribeResult{}, ErrBrowserProviderOnly
	}
	dest, err := s.resolve(ctx, cfg)
	if err != nil {
		return TranscribeResult{}, err
	}
	if dest.baseURL == nil {
		return TranscribeResult{}, ErrVoiceNotConfigured
	}
	if language := strings.TrimSpace(input.Language); language != "" {
		dest.language = language
	}
	req, err := transcriptionRequest(ctx, dest, input)
	if err != nil {
		return TranscribeResult{}, err
	}
	client := *s.client()
	// Keep the recording and credentials on the configured endpoint.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return TranscribeResult{}, ErrUpstream
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return TranscribeResult{}, ErrUpstream
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return TranscribeResult{}, upstreamError(res.StatusCode, raw, dest.apiKey)
	}
	var result struct {
		Text *string `json:"text"`
	}
	if json.Unmarshal(raw, &result) == nil && result.Text != nil {
		return TranscribeResult{strings.TrimSpace(*result.Text), "openai", dest.model}, nil
	}
	if mediaType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type")); mediaType == "text/plain" {
		return TranscribeResult{strings.TrimSpace(string(raw)), "openai", dest.model}, nil
	}
	return TranscribeResult{}, ErrUpstream
}

func transcriptionRequest(ctx context.Context, dest endpoint, input TranscribeInput) (*http.Request, error) {
	baseURL := *dest.baseURL
	endpointPath := strings.TrimRight(baseURL.EscapedPath(), "/")
	if !strings.HasSuffix(endpointPath, transcriptionPath) {
		endpointPath += transcriptionPath
	}
	baseURL.RawPath = endpointPath
	baseURL.Path, _ = url.PathUnescape(endpointPath)

	mediaType, _, _ := mime.ParseMediaType(input.ContentType)
	if !strings.HasPrefix(mediaType, "audio/") {
		mediaType = "application/octet-stream"
	}
	name := path.Base(strings.ReplaceAll(strings.TrimSpace(input.Filename), "\\", "/"))
	if name == "." || name == ".." || name == "/" || !validField(name, 255) {
		name = "recording"
	}
	if ext := path.Ext(name); ext == "" || ext == "." {
		extension := map[string]string{
			"audio/webm": ".webm", "audio/ogg": ".ogg", "audio/mp4": ".mp4",
			"audio/wav": ".wav", "audio/x-wav": ".wav", "audio/mpeg": ".mp3",
			"audio/aac": ".aac", "audio/flac": ".flac", "audio/x-m4a": ".m4a",
		}[mediaType]
		if extension == "" {
			extension = ".webm"
		}
		name = strings.TrimSuffix(name, ".") + extension
	}
	body := bytes.NewBuffer(make([]byte, 0, len(input.Audio)+1024))
	form := multipart.NewWriter(body)
	headers := make(textproto.MIMEHeader)
	headers.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": name}))
	headers.Set("Content-Type", mediaType)
	file, err := form.CreatePart(headers)
	if err != nil {
		return nil, ErrUpstream
	}
	if _, err := file.Write(input.Audio); err != nil {
		return nil, ErrUpstream
	}
	if err := form.WriteField("model", dest.model); err != nil {
		return nil, ErrUpstream
	}
	if dest.language != "" && !strings.EqualFold(dest.language, "auto") {
		if err := form.WriteField("language", dest.language); err != nil {
			return nil, ErrUpstream
		}
	}
	if err := form.Close(); err != nil {
		return nil, ErrUpstream
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL.String(), body)
	if err != nil {
		return nil, ErrUpstream
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	if dest.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+dest.apiKey)
	}
	return req, nil
}

func parseBaseURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil || !validField(raw, 2048) || parsed.Hostname() == "" || parsed.User != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("%w: voice base URL must be an HTTP or HTTPS URL", apperrors.ErrInvalidInput)
	}
	return parsed, nil
}

func isLocalHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local")
}

func validField(value string, maxLength int) bool {
	return len(value) <= maxLength && strings.IndexFunc(value, unicode.IsControl) == -1
}

func safeURL(parsed *url.URL, key string) string {
	if parsed == nil {
		return ""
	}
	safe := *parsed
	safe.RawQuery, safe.Fragment, safe.RawFragment, safe.ForceQuery = "", "", "", false
	return redactKey(safe.String(), key)
}

func maskAPIKey(key string) string {
	chars := []rune(key)
	if len(chars) == 0 {
		return ""
	}
	if len(chars) <= 7 {
		return "••••"
	}
	preview := "••••" + string(chars[len(chars)-4:])
	if strings.HasPrefix(key, "sk-") {
		preview = "sk-..." + string(chars[len(chars)-4:])
	}
	return preview
}

func redactKey(value, key string) string {
	if key != "" {
		for _, variant := range []string{key, url.QueryEscape(key), url.PathEscape(key)} {
			value = strings.ReplaceAll(value, variant, "[redacted]")
		}
	}
	return value
}

func upstreamError(status int, raw []byte, key string) error {
	var payload struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &payload) == nil && payload.Error.Message != "" {
		message := redactKey(payload.Error.Message, key)
		message = strings.Join(strings.FieldsFunc(message, func(r rune) bool {
			return unicode.IsControl(r) || unicode.IsSpace(r)
		}), " ")
		if chars := []rune(message); len(chars) > 240 {
			message = string(chars[:240]) + "…"
		}
		if message != "" {
			return fmt.Errorf("%w (HTTP %d): %s", ErrUpstream, status, message)
		}
	}
	return fmt.Errorf("%w (HTTP %d)", ErrUpstream, status)
}
