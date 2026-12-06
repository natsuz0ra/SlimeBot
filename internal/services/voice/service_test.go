package voice

import (
	"context"
	"errors"
	"strings"
	"testing"

	"slimebot/internal/apperrors"
)

type testStore map[string]string

func (s testStore) GetSetting(_ context.Context, key string) (string, error) { return s[key], nil }
func (s testStore) SetSetting(_ context.Context, key, value string) error {
	s[key] = value
	return nil
}

func TestVoiceSettingsAreLocalAndPersist(t *testing.T) {
	store := testStore{keyProvider: "openai", "voice_model": "whisper-1", "voice_api_key": "must-not-be-used"}
	service := New(store)
	status, err := service.Status(t.Context())
	if err != nil || !status.Enabled || status.Provider != "local" || status.EffectiveProvider != "local" ||
		status.Configured || status.Model != "" || status.Language != "auto" {
		t.Fatalf("default settings = %+v, %v", status, err)
	}
	model, language, provider := "moonshine-tiny", "zh", "local"
	if err := service.UpdateSettings(t.Context(), UpdateInput{Provider: &provider, Model: &model, Language: &language}); err != nil {
		t.Fatal(err)
	}
	service = New(store)
	status, err = service.Status(t.Context())
	if err != nil || !status.Configured || status.EffectiveModel != model || status.Language != language || store[keyProvider] != "local" {
		t.Fatalf("saved status = %+v, %v", status, err)
	}
}

func TestVoiceSettingsValidateBeforeWriting(t *testing.T) {
	enabled, provider, language := false, "openai", strings.Repeat("l", 17)
	model := strings.Repeat("m", 129)
	options := defaultOptions()
	options.Gesture = "invalid"
	for _, input := range []UpdateInput{
		{Enabled: &enabled, Provider: &provider},
		{Enabled: &enabled, Model: &model},
		{Enabled: &enabled, Language: &language},
		{Enabled: &enabled, Options: &options},
	} {
		store := testStore{}
		if err := New(store).UpdateSettings(t.Context(), input); !errors.Is(err, apperrors.ErrInvalidInput) || len(store) != 0 {
			t.Fatalf("invalid update should not write settings, got %v, %v", err, store)
		}
	}
}

func TestVoiceFinalizeAliasesFillersAndCleanup(t *testing.T) {
	service := New(testStore{keyModel: "test-asr"})
	options := defaultOptions()
	options.Vocabulary = []Word{{Term: "Coffee", Alias: "café"}, {Term: "SlimeBot", Alias: "slime bot"}}
	options.RemoveFillers = true
	options.CleanupEnabled = true
	options.CleanupModel = "test-editor"
	options.CorrectionCue = "correction"
	if err := service.UpdateSettings(t.Context(), UpdateInput{Options: &options}); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	service.SetCleanup(func(_ context.Context, model, text, draft, _, cue string) (string, error) {
		if model != "test-editor" || text != "Un Coffee noir. Hello SlimeBot" || draft != "draft context" || cue != "correction" {
			t.Fatalf("unexpected cleanup input: %q, %q, %q, %q", model, text, draft, cue)
		}
		return text + " Done.", nil
	})
	text, err := service.Finalize(t.Context(), status.Revision, "Un café noir. Um, Hello slime bot", "draft context")
	if err != nil || text != "Un Coffee noir. Hello SlimeBot Done." {
		t.Fatalf("cleanup: %q, %v", text, err)
	}
	model := "another-model"
	if err := service.UpdateSettings(t.Context(), UpdateInput{Model: &model}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Finalize(t.Context(), status.Revision, "stale", ""); !errors.Is(err, ErrSettingsChanged) {
		t.Fatalf("stale finalization: %v", err)
	}
}

func TestVoiceFinalizeMultiAliasesLanguageFillersAndPostCleanupAliases(t *testing.T) {
	store := testStore{keyModel: "test-asr", keyLanguage: "fr"}
	service := New(store)
	options := defaultOptions()
	options.Vocabulary = []Word{{Term: "Coffee", Aliases: []string{"café"}}, {Term: "SlimeBot", Aliases: []string{"slime bot", "slim bot"}}}
	options.RemoveFillers = true
	options.CleanupEnabled = true
	if err := service.UpdateSettings(t.Context(), UpdateInput{Options: &options}); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	service.SetCleanup(func(_ context.Context, _, text, _, _, _ string) (string, error) {
		if text != "Un Coffee et SlimeBot" {
			t.Fatalf("unexpected precleanup text %q", text)
		}
		return "Un café et slim bot.", nil
	})
	text, err := service.Finalize(t.Context(), status.Revision, "euh, Un café et slim bot", "")
	if err != nil || text != "Un Coffee et SlimeBot." {
		t.Fatalf("multi-alias cleanup = %q, %v", text, err)
	}
}

func TestSpeechFillersRespectLanguageAndWordBoundaries(t *testing.T) {
	for _, test := range []struct{ text, language, want string }{
		{"euh, bonjour", "fr", "bonjour"},
		{"äh, hallo", "de-DE", "hallo"},
		{"嗯，你好", "zh", "你好"},
		{"human ah", "en", "human"},
		{"euh, bonjour", "en", "euh, bonjour"},
	} {
		if got := removeSpeechFillers(test.text, test.language, ""); got != test.want {
			t.Errorf("removeSpeechFillers(%q, %q) = %q, want %q", test.text, test.language, got, test.want)
		}
	}
}

func TestVoiceFuzzyCorrectionIsConservative(t *testing.T) {
	words := []Word{{Term: "Coffee"}, {Term: "SlimeBot"}, {Term: "Go"}, {Term: "C++"}}
	for _, test := range []struct{ input, want string }{
		{"A coffer and slime bot", "A Coffee and SlimeBot"},
		{"A COFFER", "A COFFEE"},
		{"An unrelated sentence", "An unrelated sentence"},
		{"go to c", "Go to c"},
	} {
		if got := fuzzyVoiceTerms(test.input, words); got != test.want {
			t.Errorf("fuzzyVoiceTerms(%q) = %q, want %q", test.input, got, test.want)
		}
	}
}

func TestVoiceProjectVocabularyIsIsolatedAndMerged(t *testing.T) {
	service := New(testStore{keyModel: "test-asr"})
	options := defaultOptions()
	options.Vocabulary = []Word{{Term: "Coffee", Aliases: []string{"café"}}}
	projectWords := []Word{{Term: "SlimeBot", Aliases: []string{"slim bot"}}}
	if err := service.UpdateSettings(t.Context(), UpdateInput{Options: &options, Project: `G:\work\a`, ProjectVocabulary: &projectWords}); err != nil {
		t.Fatal(err)
	}
	statusA, err := service.Status(t.Context(), `G:\work\a`)
	if err != nil {
		t.Fatal(err)
	}
	statusB, err := service.Status(t.Context(), `G:\work\b`)
	if err != nil || len(statusA.ProjectVocabulary) != 1 || len(statusB.ProjectVocabulary) != 0 || statusA.Revision == statusB.Revision {
		t.Fatalf("project status isolation: A=%+v B=%+v err=%v", statusA, statusB, err)
	}
	textA, err := service.Finalize(t.Context(), statusA.Revision, "slim bot and café", "", `G:\work\a`)
	if err != nil || textA != "SlimeBot and Coffee" {
		t.Fatalf("project A finalize = %q, %v", textA, err)
	}
	textB, err := service.Finalize(t.Context(), statusB.Revision, "slim bot and café", "", `G:\work\b`)
	if err != nil || textB != "slim bot and Coffee" {
		t.Fatalf("project B finalize = %q, %v", textB, err)
	}
}

func TestVoiceSettingsChangeCancelsFinalization(t *testing.T) {
	service := New(testStore{keyModel: "test-asr"})
	status, err := service.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	request, finish, err := service.startRequest(t.Context(), status.Revision)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	model := "new-asr"
	if err := service.UpdateSettings(t.Context(), UpdateInput{Model: &model}); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(context.Cause(request), ErrSettingsChanged) {
		t.Fatalf("active request was not canceled: %v", context.Cause(request))
	}
}

func TestVoiceFinalizeRejectsDisabledAndOversizedText(t *testing.T) {
	service := New(testStore{keyEnabled: "false"})
	if _, err := service.Finalize(t.Context(), "any", "text", ""); !errors.Is(err, ErrVoiceDisabled) {
		t.Fatalf("disabled finalization: %v", err)
	}
	service = New(testStore{})
	if _, err := service.Finalize(t.Context(), "any", strings.Repeat("x", 24001), ""); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatalf("oversized finalization: %v", err)
	}
}

func TestVoiceSettingsNormalizeEmptyListsAndValidateStoredOptions(t *testing.T) {
	store := testStore{}
	service := New(store)
	project := t.TempDir()
	key, err := projectSettingKey(project)
	if err != nil {
		t.Fatal(err)
	}
	store[keyOptions] = `{"microphonePriority":null,"vocabulary":null}`
	store[key] = "null"
	for _, scope := range [][]string{nil, {project}} {
		status, err := service.Status(t.Context(), scope...)
		if err != nil || status.Options.MicrophonePriority == nil || status.Options.Vocabulary == nil || status.ProjectVocabulary == nil {
			t.Fatalf("invalid empty lists in status %+v: %v", status, err)
		}
	}

	options := defaultOptions()
	options.Vocabulary = nil
	options.MicrophonePriority = nil
	var empty []Word
	err = service.UpdateSettings(t.Context(), UpdateInput{Options: &options, Project: project, ProjectVocabulary: &empty})
	if err != nil || !strings.Contains(store[keyOptions], `"microphonePriority":[]`) ||
		!strings.Contains(store[keyOptions], `"vocabulary":[]`) || store[key] != "" {
		t.Fatalf("empty settings %+v: %v", store, err)
	}

	options.Vocabulary = []Word{{Term: "SlimeBot", Alias: "  "}}
	if err := service.UpdateSettings(t.Context(), UpdateInput{Options: &options}); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatalf("whitespace alias accepted: %v", err)
	}
	store[keyOptions] = `{"gesture":"corrupt"}`
	if _, err := service.Status(t.Context()); err == nil {
		t.Fatal("invalid saved options were accepted")
	}
}

func TestRemoveFillerEndsAtASCIIPeriod(t *testing.T) {
	if result := removeSpeechFillers("Um. Keep this.", "en", ""); result != "Keep this." {
		t.Fatalf("unexpected filler cleanup: %q", result)
	}
}
