package platforms

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
	"slimebot/internal/services/llm"
)

func (d *Dispatcher) modelCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	if q.arg != "" {
		if !q.allowed() {
			return commandReply(fmt.Sprintf(tr(q.zh, "你无权在此聊天中修改 /%s 设置。", "You do not have permission to change /%s in this chat."), q.name)), nil
		}
		if d.running[q.key] != nil {
			return commandReply(tr(q.zh, "当前会话正在回复中，请稍候或使用 /stop 停止。", "A reply is already running in this chat. Wait or use /stop.")), nil
		}
	}
	if q.name == "reasoning" {
		return d.reasoningCommand(ctx, q)
	}
	if strings.EqualFold(q.arg, "reset") {
		if q.current.ModelID != "" {
			q.current.ModelID = ""
			if err := d.sessions.SetPlatformSessionPreferences(ctx, q.current); err != nil {
				return commandResult{}, err
			}
		}
		return commandReply(tr(q.zh, "当前会话已恢复使用默认模型。", "This session uses the default model.")), nil
	}
	models, err := d.models.List(ctx)
	if err != nil {
		return commandResult{}, err
	}
	if len(models) == 0 {
		return commandReply(tr(q.zh, "尚未配置模型，请在设置中添加模型。", "No model is configured. Add a model in settings.")), nil
	}
	if q.arg == "" {
		return d.listCommandModels(ctx, q, models)
	}
	selected, matches := findCommandModel(q.arg, models)
	if len(matches) > 1 {
		lines := []string{tr(q.zh, "匹配到多个模型，请使用 /model <ID>。", "Multiple models match. Use /model <id>.")}
		for _, model := range matches {
			lines = append(lines, commandModelLabel(model)+" · "+model.ID)
		}
		return commandReply(strings.Join(lines, "\n")), nil
	}
	if selected.ID == "" {
		return commandReply(tr(q.zh, "未找到模型，使用 /model 查看已配置的模型。", "Model not found. Use /model to list configured models.")), nil
	}
	if q.current, err = d.ensureCommandSession(ctx, q); err != nil {
		return commandResult{}, err
	}
	q.current.ModelID = selected.ID
	if err := d.sessions.SetPlatformSessionPreferences(ctx, q.current); err != nil {
		return commandResult{}, err
	}
	q.current.Revision++
	text := tr(q.zh, "当前模型：", "Current model: ") + commandModelLabel(selected)
	if levels := commandThinkingLevels(selected.Thinking); q.buttons && q.message.choice != nil && len(levels) > 0 {
		return reasoningMenu(q, text+tr(q.zh, "\n请选择思考等级或保留当前设置。", "\nChoose a thinking level or keep the current setting."), levels), nil
	}
	return commandReply(text), nil
}

func (d *Dispatcher) listCommandModels(ctx context.Context, q commandRequest, models []domain.LLMConfig) (commandResult, error) {
	id, err := d.platformModel(ctx, q.current)
	if err != nil && !errors.Is(err, apperrors.ErrNotFound) {
		return commandResult{}, err
	}
	text := tr(q.zh, "当前模型：无", "Current model: none")
	for _, model := range models {
		if model.ID == id {
			text = tr(q.zh, "当前模型：", "Current model: ") + commandModelLabel(model)
			break
		}
	}
	if !q.allowed() {
		return commandReply(text), nil
	}
	if !q.buttons {
		lines := []string{text, tr(q.zh, "使用 /model <名称或 ID> 选择模型。", "Use /model <name or id> to select.")}
		for _, model := range models[:min(len(models), 30)] {
			lines = append(lines, "• "+commandModelLabel(model))
		}
		return commandReply(strings.Join(lines, "\n")), nil
	}
	provider := ""
	if q.message.choice != nil {
		provider = q.message.choice.provider
	}
	var options []commandOption
	seen := make(map[string]bool)
	for _, model := range models {
		key, label := commandModelProvider(model)
		if provider == "" && !seen[key] {
			options = append(options, commandOption{label: label, name: "model", provider: key})
			seen[key] = true
		}
		if provider == key {
			label := model.Name
			if model.ID == id {
				label += " ✓"
			}
			options = append(options, commandOption{label: label, name: "model", arg: model.ID})
		}
	}
	if provider == "" {
		if q.current.ModelID != "" {
			options = append(options, commandOption{label: tr(q.zh, "恢复默认", "Reset to default"), name: "model", arg: "reset"})
		}
		return pagedCommandMenu(q, text+tr(q.zh, "\n请选择服务商。", "\nChoose a provider."), options), nil
	}
	result := pagedCommandMenu(q, text+tr(q.zh, "\n请选择模型。", "\nChoose a model."), options)
	result.menu = append(result.menu, []commandOption{{label: tr(q.zh, "‹ 服务商", "‹ Providers"), name: "model"}})
	return result, nil
}

func findCommandModel(query string, models []domain.LLMConfig) (domain.LLMConfig, []domain.LLMConfig) {
	var matches []domain.LLMConfig
	for _, model := range models {
		if query == model.ID {
			return model, nil
		}
		_, provider := commandModelProvider(model)
		for _, name := range []string{model.Name, model.Model, provider + ":" + model.Model, provider + ":" + model.Name} {
			if strings.EqualFold(query, name) {
				matches = append(matches, model)
				break
			}
		}
	}
	if len(matches) == 1 {
		return matches[0], matches
	}
	return domain.LLMConfig{}, matches
}

func commandModelProvider(model domain.LLMConfig) (key, label string) {
	if model.ProviderName != "" {
		return model.ProviderID, model.ProviderName
	}
	return "protocol:" + model.Provider, model.Provider
}

func commandModelLabel(model domain.LLMConfig) string {
	_, provider := commandModelProvider(model)
	return model.Name + " (" + provider + ")"
}

func (d *Dispatcher) ensureCommandSession(ctx context.Context, q commandRequest) (domain.PlatformSession, error) {
	if q.current.SessionID != "" {
		return q.current, nil
	}
	return d.sessions.CreatePlatformSession(ctx, q.key, q.message.Platform, "")
}

func (d *Dispatcher) reasoningCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	if q.message.choice != nil && q.arg == "keep" {
		return commandReply(tr(q.zh, "已保留当前思考设置。", "Current thinking setting kept.")), nil
	}
	modelID, err := d.platformModel(ctx, q.current)
	if errors.Is(err, apperrors.ErrNotFound) {
		return commandReply(tr(q.zh, "尚未配置模型，请在设置中添加模型。", "No model is configured. Add a model in settings.")), nil
	}
	if err != nil {
		return commandResult{}, err
	}
	model, err := d.models.Get(ctx, modelID)
	if err != nil {
		return commandResult{}, err
	}
	levels := commandThinkingLevels(model.Thinking)
	if q.arg == "" {
		thinking := q.current.ThinkingLevel
		if thinking == "" {
			thinking, _, err = d.chat.ResolvePlatformRuntimeSettings(ctx)
			if err != nil {
				return commandResult{}, err
			}
		}
		if len(levels) == 0 {
			return commandReply(tr(q.zh, "此模型不支持调整思考等级。", "This model has no adjustable thinking level.")), nil
		}
		text := tr(q.zh, "当前思考等级：", "Current thinking level: ") + thinking
		if q.buttons && q.allowed() {
			return reasoningMenu(q, text, levels), nil
		}
		return commandReply(text + tr(q.zh, "\n可选等级：", "\nAvailable: ") + strings.Join(levels, ", ")), nil
	}
	level := llm.NormalizeThinkingLevel(q.arg)
	if !slices.Contains(levels, level) {
		if len(levels) == 0 {
			return commandReply(tr(q.zh, "此模型不支持调整思考等级。", "This model has no adjustable thinking level.")), nil
		}
		return commandReply(tr(q.zh, "请选择思考等级：", "Choose a thinking level: ") + strings.Join(levels, ", ")), nil
	}
	if q.current, err = d.ensureCommandSession(ctx, q); err != nil {
		return commandResult{}, err
	}
	q.current.ThinkingLevel = level
	return commandReply(tr(q.zh, "思考等级：", "Thinking level: ") + level), d.sessions.SetPlatformSessionPreferences(ctx, q.current)
}

func commandThinkingLevels(capability *domain.ThinkingCapability) []string {
	if capability == nil || capability.Mode == "none" || capability.Mode == "always" {
		return nil
	}
	if capability.Mode == "toggle" {
		return []string{llm.ThinkingLevelOff, llm.ThinkingLevelHigh}
	}
	if capability.CanDisable {
		return llm.EffortRank
	}
	return llm.EffortRank[1:]
}

func reasoningMenu(q commandRequest, text string, levels []string) commandResult {
	var rows [][]commandOption
	for i, level := range levels {
		if i%3 == 0 {
			rows = append(rows, nil)
		}
		rows[len(rows)-1] = append(rows[len(rows)-1], commandOption{label: level, name: "reasoning", arg: level})
	}
	rows = append(rows, []commandOption{{label: tr(q.zh, "保留当前设置", "Keep current"), name: "reasoning", arg: "keep"}, cancelCommandOption(q.zh)})
	return commandResult{handled: true, text: text, menu: rows, snapshot: q.current}
}
