package privacy

import (
	"errors"
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var errUnrestored = errors.New("unresolved privacy placeholder")

const (
	openBrace       = `(?:\{|%7b|&#123;|&#x7b;|&lbrace;|&lcub;)`
	closeBrace      = `(?:\}|%7d|&#125;|&#x7d;|&rbrace;|&rcub;)`
	braceSpace      = `(?:\s|%20)*`
	placeholderBody = `SB_[A-Z][A-Z0-9_]{0,23}_(?:[0-9a-f]{32}|[0-9a-f]{20})`
)

// Accept changes to the wrapper, never to the identifier. Keep bare IDs
// separate from longer identifiers, including truncated or extended hashes.
var rewrittenRE = regexp.MustCompile(`(?i)(?:` + openBrace + `{1,2}` + braceSpace + `)?(` + placeholderBody + `)(?:` + braceSpace + closeBrace + `{1,2})?`)
var encodedPrefixRE = regexp.MustCompile(`(?i)` + openBrace + braceSpace + `SB_`)

func canonicalPlaceholder(body string) string {
	cut := strings.LastIndexByte(body, '_')
	return "{{" + strings.ToUpper(body[:cut]) + "_" + strings.ToLower(body[cut+1:]) + "}}"
}

func identifierByte(b byte) bool {
	return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

func (t *transaction) reference(p string) {
	if v, ok := t.values[p]; ok {
		if t.referenced == nil {
			t.referenced = make(map[string]entry)
		}
		t.referenced[p] = v
	}
}

func (t *transaction) restoreText(text string) string {
	out, _ := t.restore(text)
	return out
}

func (t *transaction) restore(text string) (string, error) {
	return t.restoreAfter(text, false)
}

func (t *transaction) restoreAfter(text string, previousWord bool) (string, error) {
	started := time.Now()
	defer func() { t.restoreDuration += time.Since(started) }()
	if !strings.Contains(text, "_") {
		return text, nil
	}
	var out strings.Builder
	last := 0
	var err error
	// Check only original wire text. A restored literal can itself look like a placeholder.
	check := func(raw string) {
		if unresolvedRE.MatchString(raw) || encodedPrefixRE.MatchString(raw) {
			err = errUnrestored
		}
	}
	for _, m := range rewrittenRE.FindAllStringSubmatchIndex(text, -1) {
		a, z, left, right := m[0], m[1], m[2], m[3]
		if a == left && (a == 0 && previousWord || a > 0 && identifierByte(text[a-1])) || z == right && z < len(text) && identifierByte(text[z]) {
			continue
		}
		id := canonicalPlaceholder(text[left:right])
		v, ok := t.values[id]
		if !ok {
			v, ok = t.values[t.legacyIDs[id]]
		}
		if !ok {
			err = errUnrestored
			continue
		}
		before, after := text[a:left], text[right:z]
		// A single unmatched brace can be part of surrounding code.
		if after == "" && strings.TrimSpace(before) == "{" {
			a = left
		}
		if before == "" && strings.TrimSpace(after) == "}" {
			z = right
		}
		value := v.Value
		switch {
		case strings.Contains(before, "%") || strings.Contains(after, "%"):
			value = url.PathEscape(value)
		case strings.Contains(before, "&") || strings.Contains(after, "&"):
			value = html.EscapeString(value)
		}
		check(text[last:a])
		out.WriteString(text[last:a])
		out.WriteString(value)
		last = z
		t.record.Restored++
	}
	check(text[last:])
	if last == 0 {
		return text, err
	}
	out.WriteString(text[last:])
	return out.String(), err
}

// Hold only suffixes that could still become a placeholder. Bare identifiers
// need a following boundary before they are safe to replace.
var streamSuffix = regexp.MustCompile(`(?i)(?:` + openBrace + `{1,2}` + braceSpace + `(?:s(?:b(?:_[a-z0-9_]{0,57})?)?)?|s(?:b(?:_[a-z0-9_]{0,57})?)?)(?:` + braceSpace + closeBrace + `?)?(?:%[27]?|&[a-z0-9#]{0,6})?$|(?:%7?|&[a-z0-9#]{0,6})$`)

func streamCut(text string) int {
	start := max(0, len(text)-128)
	if match := streamSuffix.FindStringIndex(text[start:]); match != nil {
		cut := start + match[0]
		if cut > 0 && (text[cut] == 's' || text[cut] == 'S') && identifierByte(text[cut-1]) {
			return len(text)
		}
		return cut
	}
	return len(text)
}
