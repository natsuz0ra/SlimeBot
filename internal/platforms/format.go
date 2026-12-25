package platforms

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type messageFormat int

const (
	plainText messageFormat = iota
	plainTextWithLinks
	telegramHTML
	slackMrkdwn
	whatsappText
	googleChatText
	matrixHTML
)

var (
	lineEndings = strings.NewReplacer("\r\n", "\n", "\r", "\n")
	headingLine = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.*)$`)
	headingEnd  = regexp.MustCompile(`[ \t]+#+[ \t]*$`)
	quoteLine   = regexp.MustCompile(`^ {0,3}>[ \t]?(.*)$`)
	ruleLine    = regexp.MustCompile(`^ {0,3}(?:\*(?:[ \t]*\*){2,}|-(?:[ \t]*-){2,}|_(?:[ \t]*_){2,})[ \t]*$`)
	tableRule   = regexp.MustCompile(`^\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)+\|?$`)
	listLine    = regexp.MustCompile(`^ {0,3}([-+*]|[0-9]{1,9}[.)])[ \t]+(.*)$`)
	slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

func StripMarkdown(text string, keepLinkTargets bool) string {
	if keepLinkTargets {
		return plainTextWithLinks.render(text)
	}
	return plainText.render(text)
}

func MarkdownToTelegramHTML(text string) string { return telegramHTML.render(text) }
func MarkdownToSlackMrkdwn(text string) string  { return slackMrkdwn.render(text) }
func MarkdownToWhatsApp(text string) string     { return whatsappText.render(text) }
func MarkdownToGoogleChat(text string) string   { return googleChatText.render(text) }
func MarkdownToMatrixHTML(text string) string   { return matrixHTML.render(text) }

// SplitMarkdownText keeps fences balanced when a long code block spans messages.
// Rich-text adapters render each chunk independently to keep HTML tags separate
// from the platform's text length limits.
func SplitMarkdownText(platform, text string) []string {
	spec, _ := findPlatformSpec(platform)
	limit := spec.MaxMessageLen
	if limit <= 0 {
		limit = 4000
	}
	text = strings.TrimSpace(lineEndings.Replace(text))
	if text == "" {
		return nil
	}
	if textCutoff(text, limit, spec.MaxMessageUnit) == len(text) {
		return []string{text}
	}
	lines := strings.Split(text, "\n")
	var chunks []string
	var pending string
	flush := func() {
		chunks = append(chunks, splitMarkdownProse(pending, limit, spec.MaxMessageUnit)...)
		pending = ""
	}
	for i := 0; i < len(lines); {
		marker, _ := markdownFence(lines[i])
		if marker == "" {
			end := i + 1
			for end < len(lines) {
				if next, _ := markdownFence(lines[end]); next != "" {
					break
				}
				end++
			}
			prose := strings.Join(lines[i:end], "\n")
			if pending != "" && textCutoff(pending+prose, limit, spec.MaxMessageUnit) != len(pending)+len(prose) {
				flush()
			}
			pending += prose
			i = end
			continue
		}
		end := fencedBlockEnd(lines, i, marker)
		opening := strings.TrimSpace(lines[i])
		code := strings.Join(lines[i+1:end], "\n")
		overhead := len(opening) + len(marker) + 2
		if limit-overhead < utf8.UTFMax {
			opening, marker, overhead = "```", "```", 8
		}
		block := opening + "\n" + code + "\n" + marker
		if pending != "" {
			candidate := strings.TrimSpace(pending) + "\n" + block
			if textCutoff(candidate, limit, spec.MaxMessageUnit) == len(candidate) {
				pending = candidate + "\n"
				i = min(end+1, len(lines))
				continue
			}
			flush()
		}
		if textCutoff(block, limit, spec.MaxMessageUnit) == len(block) {
			pending = block + "\n"
		} else {
			for code != "" {
				cut := textCutoff(code, limit-overhead, spec.MaxMessageUnit)
				if cut < len(code) {
					if line := strings.LastIndexByte(code[:cut], '\n'); line > 0 {
						cut = line + 1
					}
				}
				chunks = append(chunks, opening+"\n"+code[:cut]+"\n"+marker)
				code = code[cut:]
			}
		}
		i = min(end+1, len(lines))
	}
	flush()
	return chunks
}

// BisectMessageText splits a rejected chunk near its rune midpoint, preferring
// paragraph and line boundaries. It closes and reopens any split code fence.
func BisectMessageText(text string, markdown bool) (string, string) {
	mid := utf8.RuneCountInString(text) / 2
	cut := textCutoff(text, mid, "runes")
	lineDistance, paragraphDistance := mid/2+1, mid/2+1
	var paragraphCut, runes int
	for i, r := range text {
		runes++
		if r != '\n' || i+1 == len(text) {
			continue
		}
		distance := max(mid-runes, runes-mid)
		if distance < lineDistance {
			cut, lineDistance = i+1, distance
		}
		if i > 0 && text[i-1] == '\n' && distance < paragraphDistance {
			paragraphCut, paragraphDistance = i+1, distance
		}
	}
	if paragraphCut != 0 {
		cut = paragraphCut
	}
	if !markdown {
		return text[:cut], text[cut:]
	}

	var fence, opening string
	offset := 0
	for line := range strings.SplitSeq(text, "\n") {
		if offset >= cut {
			break
		}
		end := offset + len(line)
		marker, info := markdownFence(line)
		switch {
		case fence == "" && marker != "":
			if cut <= end {
				return text[:offset], text[offset:]
			}
			fence, opening = marker, line
		case fence != "" && info == "" && strings.HasPrefix(marker, fence):
			if cut <= end {
				cut = min(end+1, len(text))
			}
			fence = ""
		}
		offset = end + 1
	}
	left, right := text[:cut], text[cut:]
	if fence != "" {
		left += "\n" + fence
		right = opening + "\n" + right
	}
	return left, right
}

type inlineCodeSpan struct {
	start, end, width int
}

func inlineCodeSpans(text string) []inlineCodeSpan {
	var spans []inlineCodeSpan
	for i := 0; i < len(text); {
		if text[i] == '\\' && i+1 < len(text) && isMarkdownPunctuation(text[i+1]) {
			i += 2
			continue
		}
		if text[i] != '`' {
			i++
			continue
		}
		width := delimiterLength(text[i:])
		if end := codeSpanEnd(text, i, width); end >= 0 {
			spans = append(spans, inlineCodeSpan{i, end + width, width})
			i = end + width
		} else {
			i += width
		}
	}
	return spans
}

func splitMarkdownProse(text string, limit int, unit string) []string {
	text = strings.TrimSpace(text)
	spans := inlineCodeSpans(text)
	if len(spans) == 0 {
		return splitTextForSend(text, limit, unit)
	}
	var chunks []string
	for start := 0; start < len(text); {
		cut := start + textCutoff(text[start:], limit, unit)
		if cut == len(text) {
			chunks = append(chunks, text[start:])
			break
		}
		if line := strings.LastIndex(text[start:cut], "\n\n"); line > 0 {
			cut = start + line
		} else if line := strings.LastIndexByte(text[start:cut], '\n'); line > 0 {
			cut = start + line
		}
		for len(spans) > 0 && spans[0].end <= cut {
			spans = spans[1:]
		}
		if len(spans) > 0 && spans[0].start < cut {
			code := spans[0]
			if code.start > start && strings.TrimSpace(text[start:code.start]) != "" {
				cut = code.start
			} else if code.width*2+2+utf8.UTFMax <= limit {
				marker := text[code.start : code.start+code.width]
				content := text[code.start+code.width : code.end-code.width]
				content = inlineCodeContent(content)
				for content != "" {
					size := textCutoff(content, limit-2*code.width-2, unit)
					part := content[:size]
					if part[0] == '`' || part[len(part)-1] == '`' || (part[0] == ' ' && part[len(part)-1] == ' ' && strings.TrimSpace(part) != "") {
						part = " " + part + " "
					}
					chunks = append(chunks, marker+part+marker)
					content = content[size:]
				}
				start = code.end
				start += len(text[start:]) - len(strings.TrimLeftFunc(text[start:], unicode.IsSpace))
				spans = spans[1:]
				continue
			}
		}
		chunks = append(chunks, strings.TrimSpace(text[start:cut]))
		start = cut + len(text[cut:]) - len(strings.TrimLeftFunc(text[cut:], unicode.IsSpace))
	}
	return chunks
}

func (f messageFormat) isHTML() bool { return f == telegramHTML || f == matrixHTML }

func (f messageFormat) escape(text string) string {
	if f.isHTML() {
		return html.EscapeString(text)
	}
	if f == slackMrkdwn {
		return slackEscape.Replace(text)
	}
	return text
}

// A fence can be longer than three characters, and its closing fence must use
// the same character. A shorter run inside the block is literal code.
func markdownFence(line string) (marker, info string) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 || trimmed == "" || (trimmed[0] != '`' && trimmed[0] != '~') {
		return "", ""
	}
	n := delimiterLength(trimmed)
	if n < 3 || (trimmed[0] == '`' && strings.ContainsRune(trimmed[n:], '`')) {
		return "", ""
	}
	return trimmed[:n], strings.TrimSpace(trimmed[n:])
}

func fencedBlockEnd(lines []string, start int, marker string) int {
	for i := start + 1; i < len(lines); i++ {
		close, info := markdownFence(lines[i])
		if len(close) >= len(marker) && close[0] == marker[0] && info == "" {
			return i
		}
	}
	return len(lines)
}

func (f messageFormat) render(text string) string {
	lines := strings.Split(strings.TrimSpace(lineEndings.Replace(text)), "\n")
	var output []string
	for i := 0; i < len(lines); {
		line := lines[i]
		if marker, _ := markdownFence(line); marker != "" {
			end := fencedBlockEnd(lines, i, marker)
			output = append(output, f.codeBlock(line, strings.Join(lines[i+1:end], "\n")))
			i = min(end+1, len(lines))
			continue
		}
		if i+1 < len(lines) && strings.Contains(line, "|") && tableRule.MatchString(strings.TrimSpace(lines[i+1])) {
			end := i + 2
			for end < len(lines) && strings.Contains(lines[end], "|") {
				end++
			}
			if f == slackMrkdwn || f.isHTML() {
				output = append(output, f.codeBlock("```", strings.Join(lines[i:end], "\n")))
			} else {
				for j, row := range lines[i:end] {
					if j != 1 {
						output = append(output, f.inline(strings.Trim(strings.TrimSpace(row), "|"), 0))
					}
				}
			}
			i = end
			continue
		}
		if match := headingLine.FindStringSubmatch(line); match != nil {
			content := f.inline(headingEnd.ReplaceAllString(match[2], ""), 0)
			if f == matrixHTML {
				tag := "h" + string(byte('0'+len(match[1])))
				content = "<" + tag + ">" + content + "</" + tag + ">"
			} else {
				content = f.emphasize(content, '*', 2)
			}
			output = append(output, content)
		} else if match := quoteLine.FindStringSubmatch(line); match != nil {
			if f.isHTML() {
				quoted := []string{f.inline(match[1], 0)}
				for i+1 < len(lines) {
					next := quoteLine.FindStringSubmatch(lines[i+1])
					if next == nil {
						break
					}
					i++
					quoted = append(quoted, f.inline(next[1], 0))
				}
				separator := "\n"
				if f == matrixHTML {
					separator = "<br>"
				}
				output = append(output, "<blockquote>"+strings.Join(quoted, separator)+"</blockquote>")
			} else {
				quote := f.inline(match[1], 0)
				if f == slackMrkdwn || f == whatsappText {
					quote = "> " + quote
				}
				output = append(output, quote)
			}
		} else if ruleLine.MatchString(line) {
			output = append(output, "")
		} else if match := listLine.FindStringSubmatch(line); match != nil && f == matrixHTML {
			tag := matrixListTag(match[1])
			var list strings.Builder
			list.WriteString("<" + tag + ">")
			for {
				list.WriteString("<li>" + f.inline(match[2], 0) + "</li>")
				if i+1 == len(lines) {
					break
				}
				match = listLine.FindStringSubmatch(lines[i+1])
				if match == nil || matrixListTag(match[1]) != tag {
					break
				}
				i++
			}
			list.WriteString("</" + tag + ">")
			output = append(output, list.String())
		} else {
			end := i + 1
			if strings.TrimSpace(line) != "" {
				for end < len(lines) && !startsMarkdownBlock(lines, end) {
					end++
				}
			}
			output = append(output, f.inline(strings.Join(lines[i:end], "\n"), 0))
			i = end - 1
		}
		i++
	}
	separator := "\n"
	if f == matrixHTML {
		separator = "<br>"
	}
	if f <= plainTextWithLinks {
		// Collapse blank prose lines while leaving whitespace inside code intact.
		return joinPlainLines(output)
	}
	return strings.TrimSpace(strings.Join(output, separator))
}

func startsMarkdownBlock(lines []string, i int) bool {
	line := lines[i]
	marker, _ := markdownFence(line)
	return strings.TrimSpace(line) == "" || marker != "" || headingLine.MatchString(line) ||
		quoteLine.MatchString(line) || ruleLine.MatchString(line) || listLine.MatchString(line) ||
		(i+1 < len(lines) && strings.Contains(line, "|") && tableRule.MatchString(strings.TrimSpace(lines[i+1])))
}

func matrixListTag(marker string) string {
	if len(marker) == 1 {
		return "ul"
	}
	return "ol"
}

func joinPlainLines(lines []string) string {
	var output strings.Builder
	newlines := 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			newlines++
			continue
		}
		if output.Len() != 0 {
			output.WriteString(strings.Repeat("\n", min(2, newlines+1)))
		}
		output.WriteString(line)
		newlines = 0
	}
	return output.String()
}

func (f messageFormat) codeBlock(opening, code string) string {
	switch {
	case f.isHTML():
		return "<pre><code>" + f.escape(code) + "</code></pre>"
	case f > plainTextWithLinks:
		marker, _ := markdownFence(opening)
		if marker[0] == '`' {
			return opening + "\n" + code + "\n" + marker
		}
		return "```\n" + code + "\n```"
	default:
		return code
	}
}

func (f messageFormat) emphasize(content string, delimiter byte, count int) string {
	if f <= plainTextWithLinks {
		return content
	}
	if count == 3 {
		return f.emphasize(f.emphasize(content, delimiter, 1), delimiter, 2)
	}
	if f.isHTML() {
		tag := "i"
		switch {
		case delimiter == '~':
			tag = "s"
			if f == matrixHTML {
				tag = "del"
			}
		case count == 2:
			tag = "b"
			if f == matrixHTML {
				tag = "strong"
			}
		case f == matrixHTML:
			tag = "em"
		}
		return "<" + tag + ">" + content + "</" + tag + ">"
	}
	marker := "_"
	if delimiter == '~' {
		marker = "~"
	} else if count == 2 {
		marker = "*"
	}
	return marker + content + marker
}

func (f messageFormat) link(label, target string, depth int) string {
	parsed, err := url.Parse(target)
	valid := err == nil && parsed.Hostname() != "" && (parsed.Scheme == "http" || parsed.Scheme == "https")
	if !valid || f == plainText {
		return f.inline(label, depth+1)
	}
	if f == plainTextWithLinks || f == whatsappText {
		if label == "" || label == target {
			return target
		}
		return f.inline(label, depth+1) + " (" + target + ")"
	}
	if label == "" {
		label = target
	}
	if f.isHTML() {
		return `<a href="` + f.escape(target) + `">` + f.inline(label, depth+1) + "</a>"
	}
	target = strings.NewReplacer("|", "%7C", "<", "%3C", ">", "%3E").Replace(target)
	label = strings.ReplaceAll(slackEscape.Replace(label), "|", "&#124;")
	if f == slackMrkdwn {
		return "<" + f.escape(target) + "|" + label + ">"
	}
	return "<" + target + "|" + label + ">"
}

func delimiterLength(text string) int {
	i := 1
	for i < len(text) && text[i] == text[0] {
		i++
	}
	return i
}

func codeSpanEnd(text string, start, width int) int {
	for i := start + width; i < len(text); {
		offset := strings.IndexByte(text[i:], '`')
		if offset < 0 {
			break
		}
		i += offset
		length := delimiterLength(text[i:])
		if width == length {
			return i
		}
		i += length
	}
	return -1
}

func inlineCodeContent(code string) string {
	if strings.HasPrefix(code, " ") && strings.HasSuffix(code, " ") && strings.Trim(code, " ") != "" {
		return code[1 : len(code)-1]
	}
	return code
}

func markdownLink(text string) (label, target string, size int) {
	start := 1
	if strings.HasPrefix(text, "![") {
		start++
	}
	depth := 1
	for i := start; i+1 < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			depth--
			if depth != 0 {
				continue
			}
			if text[i+1] != '(' {
				return "", "", 0
			}
			depth = 1
			for j := i + 2; j < len(text); j++ {
				switch text[j] {
				case '\\':
					j++
				case '(':
					depth++
				case ')':
					depth--
					if depth == 0 {
						target = strings.TrimSpace(text[i+2 : j])
						if fields := strings.Fields(target); len(fields) > 0 {
							target = strings.Trim(fields[0], "<>")
						}
						return text[start:i], target, j + 1
					}
				}
			}
			return "", "", 0
		}
	}
	return "", "", 0
}

func canEmphasize(text string, start, width int) (open, close bool) {
	prev, _ := utf8.DecodeLastRuneInString(text[:start])
	next, _ := utf8.DecodeRuneInString(text[start+width:])
	prevSpace := start == 0 || unicode.IsSpace(prev)
	nextSpace := start+width == len(text) || unicode.IsSpace(next)
	prevPunct := unicode.IsPunct(prev) || unicode.IsSymbol(prev)
	nextPunct := unicode.IsPunct(next) || unicode.IsSymbol(next)
	open = !nextSpace && (!nextPunct || prevSpace || prevPunct)
	close = !prevSpace && (!prevPunct || nextSpace || nextPunct)
	if text[start] == '_' {
		return open && (!close || prevPunct), close && (!open || nextPunct)
	}
	return open, close
}

type inlineDelimiter struct {
	position int
	char     byte
	width    int
}

func (f messageFormat) inline(text string, depth int) string {
	if depth >= 8 {
		return f.escape(text)
	}
	var tokens []string
	var delimiters []inlineDelimiter
	var literal strings.Builder
	flush := func() {
		if literal.Len() > 0 {
			text := f.escape(literal.String())
			if f == matrixHTML {
				text = strings.ReplaceAll(text, "\n", "<br>")
			}
			tokens = append(tokens, text)
			literal.Reset()
		}
	}
	for i := 0; i < len(text); {
		switch text[i] {
		case '\\':
			if i+1 < len(text) && isMarkdownPunctuation(text[i+1]) {
				literal.WriteByte(text[i+1])
				i += 2
				continue
			}
		case '`':
			width := delimiterLength(text[i:])
			if end := codeSpanEnd(text, i, width); end >= 0 {
				flush()
				code := inlineCodeContent(text[i+width : end])
				if f.isHTML() {
					code = "<code>" + f.escape(code) + "</code>"
				} else if f > plainTextWithLinks {
					code = text[i : end+width]
				}
				tokens = append(tokens, code)
				i = end + width
				continue
			}
			literal.WriteString(text[i : i+width])
			i += width
			continue
		case '[', '!':
			if text[i] == '[' || strings.HasPrefix(text[i:], "![") {
				if label, target, size := markdownLink(text[i:]); size > 0 {
					flush()
					tokens = append(tokens, f.link(label, target, depth))
					i += size
					continue
				}
			}
		case '*', '_', '~':
			width := delimiterLength(text[i:])
			open, close := canEmphasize(text, i, width)
			if width <= 3 && (text[i] != '~' || width == 2) && (open || close) {
				flush()
				remaining := width
				if close {
					for j := len(delimiters) - 1; j >= 0 && remaining > 0; j-- {
						opener := delimiters[j]
						if opener.char != text[i] {
							continue
						}
						used := min(opener.width, remaining)
						styled := f.emphasize(strings.Join(tokens[opener.position+1:], ""), opener.char, used)
						tokens = tokens[:opener.position+1]
						delimiters = delimiters[:j]
						remaining -= used
						if opener.width == used {
							tokens[opener.position] = styled
						} else {
							opener.width -= used
							tokens[opener.position] = tokens[opener.position][:opener.width]
							tokens = append(tokens, styled)
							delimiters = append(delimiters, opener)
						}
					}
				}
				if remaining > 0 {
					if open {
						delimiters = append(delimiters, inlineDelimiter{len(tokens), text[i], remaining})
					}
					tokens = append(tokens, text[i:i+remaining])
				}
				i += width
				continue
			}
			literal.WriteString(text[i : i+width])
			i += width
			continue
		}
		literal.WriteByte(text[i])
		i++
	}
	flush()
	return strings.Join(tokens, "")
}

func isMarkdownPunctuation(c byte) bool {
	return c < utf8.RuneSelf && (unicode.IsPunct(rune(c)) || unicode.IsSymbol(rune(c)))
}
