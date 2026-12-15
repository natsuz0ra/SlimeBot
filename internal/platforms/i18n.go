package platforms

import (
	"context"
	"strings"
)

func isChineseLanguage(lang string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh")
}

// SetLanguageReader installs the app language lookup before dispatch starts.
func (d *Dispatcher) SetLanguageReader(fn func(context.Context) string) {
	d.languageReader = fn
}

func (d *Dispatcher) isChinese(ctx context.Context) bool {
	if d == nil || d.languageReader == nil {
		return false
	}
	lang := strings.TrimSpace(d.languageReader(ctx))
	if lang == "" {
		lang = "zh-CN"
	}
	return isChineseLanguage(lang)
}

func tr(zh bool, zhText, enText string) string {
	if zh {
		return zhText
	}
	return enText
}

// Translate selects the app language for adapter-specific notices.
func (d *Dispatcher) Translate(ctx context.Context, zhText, enText string) string {
	return tr(d.isChinese(ctx), zhText, enText)
}

type approvalLanguageKey struct{}

// ApprovalText uses the same language as the prompt for native buttons.
func ApprovalText(ctx context.Context, zhText, enText string) string {
	zh, _ := ctx.Value(approvalLanguageKey{}).(bool)
	return tr(zh, zhText, enText)
}
