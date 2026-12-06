package voice

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
)

const (
	keyEnabled  = "voice_enabled"
	keyProvider = "voice_provider"
	keyModel    = "voice_local_model"
	keyLanguage = "voice_language"
	keyOptions  = "voice_options"
)

var (
	ErrVoiceDisabled    = errors.New("Voice input is disabled.")
	ErrSettingsChanged  = errors.New("Voice settings changed. Start a new recording.")
	ErrLocalDesktopOnly = errors.New("Local transcription requires the SlimeBot Desktop speech engine.")
	settingKeys         = []string{keyEnabled, keyProvider, keyModel, keyLanguage, keyOptions}
)

type Status struct {
	Enabled           bool    `json:"enabled"`
	Provider          string  `json:"provider"`
	Model             string  `json:"model"`
	Language          string  `json:"language"`
	EffectiveProvider string  `json:"effectiveProvider"`
	EffectiveModel    string  `json:"effectiveModel"`
	Configured        bool    `json:"configured"`
	Revision          string  `json:"revision"`
	Options           Options `json:"options"`
	ProjectVocabulary []Word  `json:"projectVocabulary"`
}

type UpdateInput struct {
	Enabled           *bool    `json:"enabled"`
	Provider          *string  `json:"provider"`
	Model             *string  `json:"model"`
	Language          *string  `json:"language"`
	Options           *Options `json:"options"`
	Project           string   `json:"project"`
	ProjectVocabulary *[]Word  `json:"projectVocabulary"`
}

type Service struct {
	store          domain.SettingsStore
	revisionSecret [32]byte
	cleanup        Cleanup
	requests       map[uint64]context.CancelCauseFunc
	nextRequestID  uint64
	mu             sync.Mutex
}

type settings struct {
	enabled           bool
	model             string
	language          string
	options           Options
	projectVocabulary []Word
}

type batchSettingsStore interface {
	GetSettings(context.Context, []string) (map[string]string, error)
	SetSettings(context.Context, map[string]string) error
}

func New(store domain.SettingsStore) *Service {
	s := &Service{store: store}
	_, _ = rand.Read(s.revisionSecret[:])
	return s
}

func (s *Service) loadSettings(ctx context.Context, project ...string) (settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.readSettings(ctx)
	if err != nil {
		return settings{}, err
	}
	if len(project) > 0 {
		cfg.projectVocabulary, err = s.readProjectVocabulary(ctx, project[0])
	}
	return cfg, err
}

func projectSettingKey(project string) (string, error) {
	project = strings.TrimSpace(project)
	if project == "" {
		return "", nil
	}
	if !validField(project, 4096) {
		return "", fmt.Errorf("%w: invalid voice project", apperrors.ErrInvalidInput)
	}
	digest := sha256.Sum256([]byte(filepath.Clean(project)))
	return "voice_project_vocabulary_" + hex.EncodeToString(digest[:]), nil
}

func (s *Service) readProjectVocabulary(ctx context.Context, project string) ([]Word, error) {
	key, err := projectSettingKey(project)
	if err != nil || key == "" {
		return []Word{}, err
	}
	raw, err := s.store.GetSetting(ctx, key)
	if err != nil {
		return nil, err
	}
	words := []Word{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &words); err != nil {
			return nil, errors.New("invalid saved project voice vocabulary")
		}
	}
	options := defaultOptions()
	options.Vocabulary = words
	options.normalizeSlices()
	if err := validateOptions(options); err != nil {
		return nil, errors.New("invalid saved project voice vocabulary")
	}
	return options.Vocabulary, nil
}

func (s *Service) readSettings(ctx context.Context) (settings, error) {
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
	cfg := settings{enabled: true, language: "auto", model: strings.TrimSpace(values[keyModel]), options: defaultOptions(), projectVocabulary: []Word{}}
	if enabled, err := strconv.ParseBool(values[keyEnabled]); err == nil {
		cfg.enabled = enabled
	}
	if raw := values[keyOptions]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &cfg.options); err != nil {
			return settings{}, errors.New("invalid saved voice options")
		}
	}
	cfg.options.normalizeSlices()
	if err := validateOptions(cfg.options); err != nil {
		return settings{}, errors.New("invalid saved voice options")
	}
	if language := strings.TrimSpace(values[keyLanguage]); language != "" {
		cfg.language = language
	}
	return cfg, nil
}

func (s *Service) Status(ctx context.Context, project ...string) (Status, error) {
	cfg, err := s.loadSettings(ctx, project...)
	if err != nil {
		return Status{}, err
	}
	return Status{
		Enabled: cfg.enabled, Provider: "local", Model: cfg.model, Language: cfg.language,
		EffectiveProvider: "local", EffectiveModel: cfg.model, Configured: cfg.model != "",
		Revision: s.revision(cfg), Options: cfg.options, ProjectVocabulary: cfg.projectVocabulary,
	}, nil
}

func effectiveVocabulary(cfg settings) []Word {
	words := make([]Word, 0, len(cfg.projectVocabulary)+len(cfg.options.Vocabulary))
	seen := map[string]bool{}
	for _, word := range append(append([]Word{}, cfg.projectVocabulary...), cfg.options.Vocabulary...) {
		key := strings.ToLower(strings.TrimSpace(word.Term))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		words = append(words, word)
		if len(words) == 128 {
			break
		}
	}
	return words
}

func (s *Service) UpdateSettings(ctx context.Context, input UpdateInput) error {
	projectKey, err := projectSettingKey(input.Project)
	if err != nil {
		return err
	}
	values := make(map[string]string)
	if input.ProjectVocabulary != nil {
		if projectKey == "" {
			return fmt.Errorf("%w: project vocabulary requires a project", apperrors.ErrInvalidInput)
		}
		options := defaultOptions()
		options.Vocabulary = *input.ProjectVocabulary
		if err := validateOptions(options); err != nil {
			return err
		}
		values[projectKey] = ""
		if len(options.Vocabulary) > 0 {
			raw, err := json.Marshal(options.Vocabulary)
			if err != nil {
				return err
			}
			values[projectKey] = string(raw)
		}
	}
	if input.Enabled != nil {
		values[keyEnabled] = strconv.FormatBool(*input.Enabled)
	}
	if input.Provider != nil && strings.TrimSpace(*input.Provider) != "local" {
		return fmt.Errorf("%w: voice recognition is local only", apperrors.ErrInvalidInput)
	}
	if input.Options != nil {
		options := *input.Options
		options.normalizeSlices()
		if err := validateOptions(options); err != nil {
			return err
		}
		raw, err := json.Marshal(options)
		if err != nil {
			return err
		}
		values[keyOptions] = string(raw)
	}
	for _, field := range []struct {
		key, name string
		value     *string
		max       int
	}{
		{keyModel, "model", input.Model, 128},
		{keyLanguage, "language", input.Language, 16},
	} {
		if field.value == nil {
			continue
		}
		value := strings.TrimSpace(*field.value)
		if !validField(*field.value, field.max) {
			return fmt.Errorf("%w: invalid voice %s", apperrors.ErrInvalidInput, field.name)
		}
		values[field.key] = value
	}
	if len(values) == 0 {
		return nil
	}
	values[keyProvider] = "local"

	s.mu.Lock()
	defer s.mu.Unlock()
	if store, ok := s.store.(batchSettingsStore); ok {
		if err := store.SetSettings(ctx, values); err != nil {
			return err
		}
	} else {
		for key, value := range values {
			if err := s.store.SetSetting(ctx, key, value); err != nil {
				return err
			}
		}
	}
	for _, cancel := range s.requests {
		cancel(ErrSettingsChanged)
	}
	return nil
}

func (s *Service) revision(cfg settings) string {
	fingerprint, _ := json.Marshal([]any{cfg.enabled, cfg.model, cfg.language, cfg.options, cfg.projectVocabulary})
	hash := hmac.New(sha256.New, s.revisionSecret[:])
	_, _ = hash.Write(fingerprint)
	return base64.RawURLEncoding.EncodeToString(hash.Sum(nil))
}

func (s *Service) startRequest(ctx context.Context, revision string, project ...string) (context.Context, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.readSettings(ctx)
	if err == nil && len(project) > 0 {
		cfg.projectVocabulary, err = s.readProjectVocabulary(ctx, project[0])
	}
	if err != nil {
		return nil, nil, err
	}
	if revision != s.revision(cfg) {
		return nil, nil, ErrSettingsChanged
	}
	request, cancel := context.WithCancelCause(ctx)
	if s.requests == nil {
		s.requests = make(map[uint64]context.CancelCauseFunc)
	}
	s.nextRequestID++
	id := s.nextRequestID
	s.requests[id] = cancel
	return request, func() {
		s.mu.Lock()
		delete(s.requests, id)
		s.mu.Unlock()
		cancel(nil)
	}, nil
}

func validField(value string, maxLength int) bool {
	return len(value) <= maxLength && strings.IndexFunc(value, unicode.IsControl) == -1
}
