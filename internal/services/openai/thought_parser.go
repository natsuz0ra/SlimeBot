package openai

import "strings"

var thoughtTags = []string{"<think>", "<thought>", "<thinking>"}

// thoughtParser separates inline reasoning without interpreting examples in
// Markdown fences as protocol markers. Incomplete markers stay across chunks.
type thoughtParser struct {
	pending           string
	closeTag          string
	fence             byte
	fenceLength       int
	indent            int
	onText, onThought func(string) error
}

func (p *thoughtParser) feed(chunk string, final bool) error {
	input := p.pending + chunk
	p.pending = ""
	start := 0
	for i := 0; i < len(input); {
		rest := input[i:]
		var tag string
		var length int
		var partial bool

		switch {
		case rest[0] == '<' && p.fence == 0:
			tag, partial = p.thoughtTag(rest)
		case p.indent >= 0 && p.indent <= 3 && (rest[0] == '\x60' || rest[0] == '~') &&
			(p.fence == 0 || p.fence == rest[0]):
			length, partial = p.fenceMarker(rest, final)
		}
		if partial && !final {
			p.pending = rest
			return p.emit(input[start:i])
		}
		if tag != "" {
			if err := p.emit(input[start:i]); err != nil {
				return err
			}
			if p.closeTag == "" {
				p.closeTag = "</" + tag[1:]
			} else {
				p.closeTag = ""
			}
			i += len(tag)
			start = i
			continue
		}
		if length > 0 {
			if p.fence == 0 {
				p.fence, p.fenceLength = rest[0], length
			} else {
				p.fence, p.fenceLength = 0, 0
			}
			p.indent = -1
			i += length
			continue
		}
		switch rest[0] {
		case '\n':
			p.indent = 0
		case ' ':
			if p.indent >= 0 {
				p.indent++
			}
		default:
			p.indent = -1
		}
		i++
	}
	return p.emit(input[start:])
}

func (p *thoughtParser) emit(value string) error {
	if value == "" {
		return nil
	}
	if p.closeTag != "" {
		return p.onThought(value)
	}
	return p.onText(value)
}

func (p *thoughtParser) thoughtTag(input string) (string, bool) {
	tags := thoughtTags
	if p.closeTag != "" {
		tags = []string{p.closeTag}
	}
	for _, tag := range tags {
		if len(input) >= len(tag) {
			if strings.EqualFold(input[:len(tag)], tag) {
				return tag, false
			}
		} else if strings.EqualFold(input, tag[:len(input)]) {
			return "", true
		}
	}
	return "", false
}

func (p *thoughtParser) fenceMarker(input string, final bool) (int, bool) {
	n := 1
	for n < len(input) && input[n] == input[0] {
		n++
	}
	if n == len(input) && !final {
		return 0, true
	}
	if p.fence == 0 && n >= 3 {
		return n, false
	}
	if p.fence != 0 && n >= p.fenceLength {
		trailing, _, lineEnded := strings.Cut(input[n:], "\n")
		if strings.TrimSpace(trailing) == "" {
			if lineEnded || final {
				return n, false
			}
			return 0, true
		}
	}
	return 0, false
}
