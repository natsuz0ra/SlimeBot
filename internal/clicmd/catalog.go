package clicmd

import (
	"cmp"
	"slices"
	"strings"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	service "slimebot/internal/services/config"
)

type providerView struct {
	domain.LLMProvider
	Key string `json:"apiKey,omitempty"`
}

func (c *invocation) providerView(p domain.LLMProvider) providerView {
	key := p.APIKey
	if !c.has("--reveal") {
		p.BaseURL = safeURL(p.BaseURL)
		if key != "" {
			key = hidden
		}
		for name := range p.Headers {
			p.Headers[name] = hidden
		}
	}
	return providerView{p, key}
}

func (c *invocation) providers() error {
	svc := service.NewLLMConfigService(c.store, c.cfg.DefaultContextSize)
	switch c.action {
	case "list":
		providers, err := svc.ListProviders(c.ctx)
		if err != nil {
			return err
		}
		views := make([]providerView, 0, len(providers))
		for _, p := range providers {
			views = append(views, c.providerView(p))
		}
		return c.output(views)
	case "presets":
		search := strings.ToLower(c.flag("--search"))
		items := []service.ProviderPreset{}
		for _, p := range service.ListProviderPresets().Presets {
			if strings.Contains(strings.ToLower(p.ID+" "+p.Name), search) {
				items = append(items, p)
			}
		}
		return c.output(items)
	}
	id := c.args[0]
	switch c.action {
	case "add":
		input := service.LLMProviderInput{Name: c.flag("--name"), BaseURL: c.flag("--base-url"), Protocol: c.flag("--protocol"), APIKey: c.flag("--api-key")}
		for _, p := range service.ListProviderPresets().Presets {
			if p.ID == id {
				input.PresetID = id
				input.Name = cmp.Or(input.Name, p.Name)
				break
			}
		}
		if input.APIKey == "" && !service.ProviderPresetAllowsNoAPIKey(input.PresetID) {
			return invalid("--api-key is required")
		}
		input.Name = cmp.Or(input.Name, id)
		if input.PresetID == "" {
			input.Protocol = cmp.Or(input.Protocol, "openai")
		}
		p, err := service.PrepareProvider(input)
		if err != nil {
			return UsageError{Err: err}
		}
		if err = c.store.AddNamedProvider(c.ctx, id, p); err != nil {
			return err
		}
		p.ID = id
		p.HasAPIKey = p.APIKey != ""
		return c.output(c.providerView(p))
	case "remove":
		if _, err := c.store.GetLLMProvider(c.ctx, id); err != nil {
			return err
		}
		return c.done(svc.DeleteProvider(c.ctx, id))
	}
	items, err := svc.DiscoverModels(c.ctx, id)
	if err != nil {
		return err
	}
	if c.has("--add") {
		models := make([]domain.LLMConfig, 0, len(items))
		for _, m := range items {
			size, source := m.ContextSize, "detected"
			if size <= 0 {
				size, source = c.cfg.DefaultContextSize, "fallback"
			}
			models = append(models, domain.LLMConfig{Name: m.Name, Model: m.ID, ContextSize: size, ContextSizeSource: source})
		}
		if err = c.store.ImportModels(c.ctx, id, models); err != nil {
			return err
		}
	}
	return c.output(items)
}

func (c *invocation) models() error {
	svc := service.NewLLMConfigService(c.store, c.cfg.DefaultContextSize)
	if c.action == "list" {
		items, err := svc.List(c.ctx)
		if err != nil {
			return err
		}
		if !c.has("--reveal") {
			for i := range items {
				items[i].BaseURL = safeURL(items[i].BaseURL)
			}
		}
		if provider := c.flag("--provider"); provider != "" {
			items = slices.DeleteFunc(items, func(m domain.LLMConfig) bool { return m.ProviderID != provider })
		}
		return c.output(items)
	}
	id := c.args[0]
	if c.action == "add" {
		size, err := c.positive("--context", 0)
		if err != nil {
			return err
		}
		model, err := svc.Create(c.ctx, service.LLMConfigInput{ProviderID: id, Model: c.args[1], Name: c.flag("--name"), ContextSize: size})
		if err != nil {
			return err
		}
		if !c.has("--reveal") {
			model.BaseURL = safeURL(model.BaseURL)
		}
		return c.output(model)
	}
	if _, err := svc.Get(c.ctx, id); err != nil {
		return err
	}
	if c.action == "remove" {
		return c.done(svc.Delete(c.ctx, id))
	}
	scope := cmp.Or(c.flag("--scope"), "default")
	key, ok := map[string]string{"default": constants.SettingDefaultModel, "platform": constants.SettingMessagePlatformDefaultModel, "schedule": constants.SettingScheduledTaskDefaultModel}[scope]
	if !ok {
		return invalid("invalid model scope %q", scope)
	}
	return c.done(c.store.SetSetting(c.ctx, key, id))
}
