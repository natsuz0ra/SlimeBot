package platforms

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStripMarkdown(t *testing.T) {
	markdown := "### Heading ###\r\n> **strong** and __bold__, *em* and _italic_, ~~old~~\r\n\r\n---\r\n" +
		"\r\nfoo_bar_baz and **a _nested_ word**\n[**docs**](https://example.com/a_(b)) " +
		"[https://example.com](https://example.com) [mail](mailto:a@b.test) ![diagram](https://example.com/map.png)\n\n" +
		"`foo__bar **literal**` and ``let x = `a`;``\n\n````go\n  fmt.Println(\"**literal**\")\n\n\n```\n````"
	withoutLinks := "Heading\nstrong and bold, em and italic, old\n\nfoo_bar_baz and a nested word\n" +
		"docs https://example.com mail diagram\n\nfoo__bar **literal** and let x = `a`;\n\n  fmt.Println(\"**literal**\")\n\n\n```"
	withLinks := strings.Replace(withoutLinks, "docs https://example.com mail diagram",
		"docs (https://example.com/a_(b)) https://example.com mail diagram (https://example.com/map.png)", 1)
	for _, tc := range []struct {
		keep bool
		want string
	}{{false, withoutLinks}, {true, withLinks}} {
		if got := StripMarkdown(markdown, tc.keep); got != tc.want {
			t.Errorf("StripMarkdown with links %t\ngot:  %q\nwant: %q", tc.keep, got, tc.want)
		}
	}
}

func TestMarkdownDialects(t *testing.T) {
	const input = "## Heading\n**bold** _italic_ ~~strike~~ & <tag>\n[docs](https://example.com?a=1&b=2)\n`<x> & **code**`"
	for _, tc := range []struct {
		name   string
		format func(string) string
		want   string
	}{
		{"telegram", MarkdownToTelegramHTML, "<b>Heading</b>\n<b>bold</b> <i>italic</i> <s>strike</s> &amp; &lt;tag&gt;\n" +
			`<a href="https://example.com?a=1&amp;b=2">docs</a>` + "\n<code>&lt;x&gt; &amp; **code**</code>"},
		{"slack", MarkdownToSlackMrkdwn, "*Heading*\n*bold* _italic_ ~strike~ &amp; &lt;tag&gt;\n<https://example.com?a=1&amp;b=2|docs>\n`<x> & **code**`"},
		{"whatsapp", MarkdownToWhatsApp, "*Heading*\n*bold* _italic_ ~strike~ & <tag>\ndocs (https://example.com?a=1&b=2)\n`<x> & **code**`"},
		{"google chat", MarkdownToGoogleChat, "*Heading*\n*bold* _italic_ ~strike~ & <tag>\n<https://example.com?a=1&b=2|docs>\n`<x> & **code**`"},
		{"matrix", MarkdownToMatrixHTML, "<h2>Heading</h2><br><strong>bold</strong> <em>italic</em> <del>strike</del> &amp; &lt;tag&gt;<br>" +
			`<a href="https://example.com?a=1&amp;b=2">docs</a>` + "<br><code>&lt;x&gt; &amp; **code**</code>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.format(input); got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
			if got := tc.format("[unsafe](javascript:alert(1))"); got != "unsafe" {
				t.Errorf("unsafe link rendered as %q", got)
			}
		})
	}
}

func TestMarkdownRichBlocks(t *testing.T) {
	const table = "| A | B |\n| :- | -: |\n| 1 | 2 |"
	if got := MarkdownToSlackMrkdwn(table); got != "```\n"+table+"\n```" {
		t.Errorf("Slack table = %q", got)
	}
	if got := MarkdownToTelegramHTML(table); got != "<pre><code>"+table+"</code></pre>" {
		t.Errorf("Telegram table = %q", got)
	}
	const quoteAndCode = "> quoted **text**\n> another line\n\n```go\n  <f>(\"**literal**\")\n```"
	want := "<blockquote>quoted <b>text</b>\nanother line</blockquote>\n\n<pre><code>  &lt;f&gt;(&#34;**literal**&#34;)</code></pre>"
	if got := MarkdownToTelegramHTML(quoteAndCode); got != want {
		t.Errorf("Telegram quote and code = %q", got)
	}
	if got := MarkdownToMatrixHTML("- first\n- **second**\n\n1. third"); got != "<ul><li>first</li><li><strong>second</strong></li></ul><br><br><ol><li>third</li></ol>" {
		t.Errorf("Matrix lists = %q", got)
	}
	if got := MarkdownToTelegramHTML("**bold and *italic***"); got != "<b>bold and <i>italic</i></b>" {
		t.Errorf("nested emphases = %q", got)
	}
}

func TestSplitMarkdownTextPreservesLongCode(t *testing.T) {
	const opening, closing = "````go\n", "\n````"
	code := strings.Repeat("  <a> **foo_bar** 符号\n", 420) + "  last line"
	var reconstructed strings.Builder
	chunks := SplitMarkdownText("telegram", "Intro\n"+opening+code+closing+"\n**after**")
	if len(chunks) < 4 || chunks[0] != "Intro" || chunks[len(chunks)-1] != "**after**" {
		t.Fatalf("unexpected chunks: %d", len(chunks))
	}
	for _, chunk := range chunks[1 : len(chunks)-1] {
		if utf8.RuneCountInString(chunk) > 3500 || !strings.HasPrefix(chunk, opening) || !strings.HasSuffix(chunk, closing) {
			t.Fatalf("invalid code chunk with %d runes", utf8.RuneCountInString(chunk))
		}
		reconstructed.WriteString(strings.TrimSuffix(strings.TrimPrefix(chunk, opening), closing))
		rich := MarkdownToTelegramHTML(chunk)
		if !strings.HasPrefix(rich, "<pre><code>") || !strings.HasSuffix(rich, "</code></pre>") || strings.Contains(rich, "<a>") {
			t.Fatalf("invalid rendered code chunk with %d runes", utf8.RuneCountInString(rich))
		}
	}
	if reconstructed.String() != code {
		t.Fatal("chunking changed the code")
	}
}

func TestSplitMarkdownTextProtectsInlineCodeAtBoundary(t *testing.T) {
	const literal = "**the code**"
	prefix := strings.Repeat("x", 3498)
	chunks := SplitMarkdownText("telegram", prefix+" `"+literal+"` tail")
	if len(chunks) != 2 || chunks[0] != prefix || MarkdownToTelegramHTML(chunks[1]) != "<code>"+literal+"</code> tail" {
		t.Fatal("short inline code was split at the boundary")
	}
	large := strings.Repeat(literal+" ", 300) + "end"
	chunks = SplitMarkdownText("telegram", "`"+large+"`")
	var reconstructed strings.Builder
	for _, chunk := range chunks {
		formatted := MarkdownToTelegramHTML(chunk)
		if !strings.HasPrefix(formatted, "<code>") || !strings.HasSuffix(formatted, "</code>") || utf8.RuneCountInString(chunk) > 3500 {
			t.Fatal("long inline code was split without wrapping")
		}
		reconstructed.WriteString(strings.TrimSuffix(strings.TrimPrefix(formatted, "<code>"), "</code>"))
	}
	if reconstructed.String() != large {
		t.Fatal("chunking changed the inline code")
	}
}

func TestUnicodeMarkdownPayloadLimits(t *testing.T) {
	for _, platform := range []string{"ntfy", "telegram", "discord", "line"} {
		spec, _ := LookupPlatformSpec(platform)
		code := strings.Repeat("汉🚀", 2300)
		chunks := SplitMarkdownText(platform, "~~~go\n"+code+"\n~~~")
		var body strings.Builder
		for _, chunk := range chunks {
			if !utf8.ValidString(chunk) || textCutoff(chunk, spec.MaxMessageLen, spec.MaxMessageUnit) != len(chunk) {
				t.Fatalf("%s: invalid chunk", platform)
			}
			body.WriteString(strings.TrimSuffix(strings.TrimPrefix(chunk, "~~~go\n"), "\n~~~"))
		}
		if body.String() != code {
			t.Errorf("%s: code changed", platform)
		}
	}
}
