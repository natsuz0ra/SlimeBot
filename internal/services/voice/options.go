package voice

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"slimebot/internal/apperrors"
)

type Word struct {
	Term    string   `json:"term"`
	Alias   string   `json:"alias,omitempty"`
	Aliases []string `json:"aliases,omitempty"`
}

type Options struct {
	MicrophoneID        string   `json:"microphoneId"`
	MicrophonePriority  []string `json:"microphonePriority"`
	Gesture             string   `json:"gesture"`
	Shortcut            string   `json:"shortcut"`
	FilterSilence       bool     `json:"filterSilence"`
	Preview             bool     `json:"preview"`
	Translate           bool     `json:"translate"`
	RemoveFillers       bool     `json:"removeFillers"`
	Vocabulary          []Word   `json:"vocabulary"`
	Prompt              string   `json:"prompt"`
	Acceleration        string   `json:"acceleration"`
	Idle                string   `json:"idle"`
	CleanupEnabled      bool     `json:"cleanupEnabled"`
	CleanupModel        string   `json:"cleanupModel"`
	CleanupInstructions string   `json:"cleanupInstructions"`
	CorrectionCue       string   `json:"correctionCue"`
}

func defaultOptions() Options {
	return Options{Gesture: "both", Shortcut: "mod+shift+d", FilterSilence: true, Preview: true, Acceleration: "auto", Idle: "5min", MicrophonePriority: []string{}, Vocabulary: []Word{}}
}

func (options *Options) normalizeSlices() {
	if options.MicrophonePriority == nil {
		options.MicrophonePriority = []string{}
	}
	if options.Vocabulary == nil {
		options.Vocabulary = []Word{}
	}
}

func validateOptions(options Options) error {
	fail := fmt.Errorf("%w: invalid voice recognition options", apperrors.ErrInvalidInput)
	switch options.Gesture {
	case "both", "hold", "toggle":
	default:
		return fail
	}
	switch options.Idle {
	case "immediately", "2min", "5min", "10min", "15min", "1h", "never":
	default:
		return fail
	}
	if !validField(options.Acceleration, 256) ||
		(options.Acceleration != "cpu" && options.Acceleration != "auto" && !strings.HasPrefix(options.Acceleration, "gpu:")) {
		return fail
	}
	if !validField(options.MicrophoneID, 256) || !validField(options.CleanupModel, 256) ||
		!validField(options.Shortcut, 64) || !validField(options.CorrectionCue, 128) || !validMultiline(options.Prompt, 2000) ||
		!validMultiline(options.CleanupInstructions, 2000) || len(options.Vocabulary) > 128 || len(options.MicrophonePriority) > 16 {
		return fail
	}
	for _, id := range options.MicrophonePriority {
		if !validField(id, 256) {
			return fail
		}
	}
	for _, word := range options.Vocabulary {
		if strings.TrimSpace(word.Term) == "" || !validField(word.Term, 128) || !validField(word.Alias, 128) ||
			(word.Alias != "" && strings.TrimSpace(word.Alias) == "") || len(word.Aliases) > 8 {
			return fail
		}
		for _, alias := range word.Aliases {
			if strings.TrimSpace(alias) == "" || !validField(alias, 128) {
				return fail
			}
		}
	}
	return nil
}

func validMultiline(text string, size int) bool {
	return len(text) <= size && strings.IndexFunc(text, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
	}) < 0
}

type Cleanup func(context.Context, string, string, string, string, string) (string, error)

func (s *Service) SetCleanup(cleanup Cleanup) {
	s.cleanup = cleanup
}

func (s *Service) finalizeText(ctx context.Context, text, draft string, options Options, language string) string {
	text = correctVoiceText(text, options.Vocabulary)
	if options.RemoveFillers {
		text = removeSpeechFillers(text, language, options.CorrectionCue)
	}
	text = strings.TrimSpace(text)
	if text == "" || !options.CleanupEnabled || s.cleanup == nil || len(text) > 24000 {
		return text
	}
	if chars := []rune(draft); len(chars) > 500 {
		draft = string(chars[len(chars)-500:])
	}
	cleanupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cleaned, err := s.cleanup(cleanupCtx, options.CleanupModel, text, draft, options.CleanupInstructions, options.CorrectionCue)
	if err == nil && strings.TrimSpace(cleaned) != "" && len(cleaned) <= 24000 {
		return correctVoiceText(strings.TrimSpace(cleaned), options.Vocabulary)
	}
	return text
}

func applyVoiceAliases(text string, vocabulary []Word) string {
	for _, word := range vocabulary {
		aliases := append([]string{}, word.Aliases...)
		if word.Alias != "" {
			aliases = append(aliases, word.Alias)
		}
		sort.SliceStable(aliases, func(i, j int) bool { return len(aliases[i]) > len(aliases[j]) })
		for _, alias := range aliases {
			text = replaceVoiceAlias(text, Word{Term: word.Term, Alias: alias})
		}
	}
	return text
}

func correctVoiceText(text string, vocabulary []Word) string {
	return fuzzyVoiceTerms(applyVoiceAliases(text, vocabulary), vocabulary)
}

func replaceVoiceAlias(text string, word Word) string {
	matches := regexp.MustCompile("(?i)"+regexp.QuoteMeta(word.Alias)).FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	bounded := latinWord(word.Alias)
	isWord := func(r rune) bool { return unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.Pc) }
	var result strings.Builder
	cursor := 0
	for _, match := range matches {
		if bounded {
			before, beforeSize := utf8.DecodeLastRuneInString(text[:match[0]])
			after, afterSize := utf8.DecodeRuneInString(text[match[1]:])
			if beforeSize > 0 && isWord(before) || afterSize > 0 && isWord(after) {
				continue
			}
		}
		result.WriteString(text[cursor:match[0]])
		result.WriteString(word.Term)
		cursor = match[1]
	}
	result.WriteString(text[cursor:])
	return result.String()
}

func latinWord(value string) bool {
	for _, r := range value {
		if !unicode.In(r, unicode.Latin) && !unicode.IsSpace(r) && !unicode.IsNumber(r) {
			return false
		}
	}
	return true
}

func (s *Service) Finalize(ctx context.Context, revision, text, draft string, project ...string) (string, error) {
	if len(text) > 24000 || len(draft) > 8000 {
		return "", apperrors.ErrInvalidInput
	}
	cfg, err := s.loadSettings(ctx, project...)
	if err != nil {
		return "", err
	}
	if !cfg.enabled {
		return "", ErrVoiceDisabled
	}
	if revision != s.revision(cfg) {
		return "", ErrSettingsChanged
	}
	request, finish, err := s.startRequest(ctx, revision, project...)
	if err != nil {
		return "", err
	}
	defer finish()
	cfg.options.Vocabulary = effectiveVocabulary(cfg)
	return s.finalizeText(request, text, draft, cfg.options, cfg.language), context.Cause(request)
}
