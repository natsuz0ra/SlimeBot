package voice

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var voiceLatinToken = regexp.MustCompile(`[A-Za-z0-9]+(?:['’-][A-Za-z0-9]+)*`)

type voiceToken struct {
	start int
	end   int
}

type voiceTermKey struct {
	term string
	key  string
}

type voiceTermMatch struct {
	term  string
	score float64
	count int
}

func fuzzyVoiceTerms(text string, vocabulary []Word) string {
	keys := make([]voiceTermKey, 0, len(vocabulary))
	seen := map[string]bool{}
	for _, word := range vocabulary {
		for _, source := range []string{word.Term, strings.ReplaceAll(word.Term, "&", " and ")} {
			key, ascii := voiceASCIIKey(source)
			if !ascii || seen[key] || (len(key) < 2 && key != strings.ToLower(strings.Join(strings.Fields(source), ""))) {
				continue
			}
			seen[key] = true
			keys = append(keys, voiceTermKey{term: word.Term, key: key})
		}
	}
	if len(keys) == 0 {
		return text
	}
	matches := voiceLatinToken.FindAllStringIndex(text, -1)
	tokens := make([]voiceToken, 0, len(matches))
	for _, match := range matches {
		tokens = append(tokens, voiceToken{start: match[0], end: match[1]})
	}
	var output strings.Builder
	cursor := 0
	for index := 0; index < len(tokens); {
		var best *voiceTermMatch
		for count := min(4, len(tokens)-index); count >= 1; count-- {
			phraseTokens := tokens[index : index+count]
			valid := true
			for offset := 0; offset+1 < len(phraseTokens); offset++ {
				separator := text[phraseTokens[offset].end:phraseTokens[offset+1].start]
				if strings.Trim(separator, " \t") != "" {
					valid = false
					break
				}
			}
			if !valid {
				continue
			}
			phrase := text[phraseTokens[0].start:phraseTokens[len(phraseTokens)-1].end]
			term, score, ok := bestVoiceTerm(phrase, keys)
			if ok && (best == nil || score < best.score || score == best.score && count < best.count) {
				best = &voiceTermMatch{term: term, score: score, count: count}
			}
		}
		if best == nil {
			index++
			continue
		}
		first, last := tokens[index], tokens[index+best.count-1]
		output.WriteString(text[cursor:first.start])
		output.WriteString(preserveVoiceCase(text[first.start:last.end], best.term))
		cursor = last.end
		index += best.count
	}
	output.WriteString(text[cursor:])
	return output.String()
}

func voiceASCIIKey(value string) (string, bool) {
	var key strings.Builder
	for _, r := range value {
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			continue
		}
		if r > unicode.MaxASCII {
			return "", false
		}
		key.WriteRune(unicode.ToLower(r))
	}
	return key.String(), true
}

func bestVoiceTerm(phrase string, keys []voiceTermKey) (string, float64, bool) {
	candidate, ascii := voiceASCIIKey(phrase)
	if !ascii || len(candidate) == 0 || len(candidate) > 50 {
		return "", 0, false
	}
	bestTerm := ""
	bestScore := 0.18
	for _, custom := range keys {
		if min(len(candidate), len(custom.key)) < 4 && candidate != custom.key {
			continue
		}
		longest := max(len(candidate), len(custom.key))
		difference := len(candidate) - len(custom.key)
		if difference < 0 {
			difference = -difference
		}
		if longest == 0 || difference > max(int(float64(longest)*0.25), 2) {
			continue
		}
		distance := float64(voiceEditDistance(candidate, custom.key)) / float64(longest)
		score := distance
		if voiceASCIILetters(candidate) && voiceASCIILetters(custom.key) && voiceSoundex(candidate) == voiceSoundex(custom.key) {
			score *= 0.3
		}
		if score < bestScore {
			bestTerm, bestScore = custom.term, score
		}
	}
	return bestTerm, bestScore, bestTerm != ""
}

func voiceASCIILetters(value string) bool {
	for _, r := range value {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return value != ""
}

func voiceSoundex(value string) string {
	upper := strings.ToUpper(value)
	code := func(r rune) byte {
		switch {
		case strings.ContainsRune("BFPV", r):
			return '1'
		case strings.ContainsRune("CGJKQSXZ", r):
			return '2'
		case strings.ContainsRune("DT", r):
			return '3'
		case r == 'L':
			return '4'
		case strings.ContainsRune("MN", r):
			return '5'
		case r == 'R':
			return '6'
		default:
			return '0'
		}
	}
	first, _ := utf8.DecodeRuneInString(upper)
	previous := code(first)
	result := []rune{first}
	for _, r := range upper[len(string(first)):] {
		next := code(r)
		if next != '0' && next != previous {
			result = append(result, rune(next))
		}
		previous = next
	}
	for len(result) < 4 {
		result = append(result, '0')
	}
	return string(result[:4])
}

func voiceEditDistance(left, right string) int {
	previous := make([]int, len(right)+1)
	for index := range previous {
		previous[index] = index
	}
	for leftIndex := range len(left) {
		current := make([]int, len(right)+1)
		current[0] = leftIndex + 1
		for rightIndex := range len(right) {
			cost := 0
			if left[leftIndex] != right[rightIndex] {
				cost = 1
			}
			current[rightIndex+1] = min(current[rightIndex]+1, previous[rightIndex+1]+1, previous[rightIndex]+cost)
		}
		previous = current
	}
	return previous[len(right)]
}

func preserveVoiceCase(original, replacement string) string {
	letters := []rune(original)
	allUpper := false
	for _, r := range letters {
		if unicode.IsLetter(r) {
			allUpper = true
			if unicode.IsLower(r) {
				allUpper = false
				break
			}
		}
	}
	if allUpper {
		return strings.ToUpper(replacement)
	}
	first, _ := utf8.DecodeRuneInString(original)
	if unicode.IsUpper(first) && replacement == strings.ToLower(replacement) {
		replacementRunes := []rune(replacement)
		replacementRunes[0] = unicode.ToUpper(replacementRunes[0])
		return string(replacementRunes)
	}
	return replacement
}
