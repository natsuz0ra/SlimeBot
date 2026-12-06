package voice

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	horizontalSpaces = regexp.MustCompile(`[^\S\r\n]{2,}`)
	newlineSpaces    = regexp.MustCompile(`[^\S\r\n]*([\r\n])[^\S\r\n]*`)
)

func removeSpeechFillers(text, language, correctionCue string) string {
	parts := strings.FieldsFunc(language, func(r rune) bool { return r == '-' || r == '_' })
	base := "auto"
	if len(parts) > 0 {
		base = strings.ToLower(parts[0])
	}
	words := []string{"uh", "uhm", "umm", "uhh", "uhhh", "ehh", "ehm", "ahm", "hmm", "hm", "mmm", "хм", "ммм"}
	local := map[string][]string{
		"en": {"um", "ah", "eh", "erm"},
		"de": {"äh", "ähm"},
		"fr": {"euh"},
		"zh": {"嗯", "嗯嗯", "呃", "呃呃"},
	}
	if base == "auto" || base == "" {
		for _, values := range local {
			words = append(words, values...)
		}
	} else {
		words = append(words, local[base]...)
	}
	seen := make(map[string]bool, len(words))
	unique := words[:0]
	for _, word := range words {
		if !seen[word] {
			seen[word] = true
			unique = append(unique, word)
		}
	}
	sort.Slice(unique, func(i, j int) bool { return len(unique[i]) > len(unique[j]) })
	for index, word := range unique {
		unique[index] = regexp.QuoteMeta(word)
	}
	pattern := regexp.MustCompile(`(?i)(?:` + strings.Join(unique, "|") + `)[,，.。]?`)
	cue := strings.TrimSpace(correctionCue)
	// Apply word-boundary checks with byte offsets from the original text.
	var output strings.Builder
	cursor := 0
	for _, match := range pattern.FindAllStringIndex(text, -1) {
		start, end := match[0], match[1]
		before, beforeSize := utf8.DecodeLastRuneInString(text[:start])
		value := text[start:end]
		word := strings.TrimRight(value, ",，.。")
		after, afterSize := utf8.DecodeRuneInString(text[start+len(word):])
		bounded := func(r rune) bool { return unicode.In(r, unicode.L, unicode.N, unicode.Pc) }
		if (beforeSize > 0 && bounded(before)) || (afterSize > 0 && bounded(after)) || (cue != "" && strings.EqualFold(word, cue)) {
			output.WriteString(text[cursor:end])
		} else {
			output.WriteString(text[cursor:start])
		}
		cursor = end
	}
	output.WriteString(text[cursor:])
	result := output.String()
	result = horizontalSpaces.ReplaceAllString(result, " ")
	result = newlineSpaces.ReplaceAllString(result, "$1")
	return strings.TrimSpace(result)
}
