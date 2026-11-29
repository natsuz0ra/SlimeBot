package agent_test

import (
	"slices"
	"testing"

	"slimebot/internal/domain"
	"slimebot/internal/services/llm"

	sdk "github.com/coder/acp-go-sdk"
)

func TestSessionConfigUsesSelectedModelThinkingLevels(t *testing.T) {
	options := baseOptions(&fakeChat{}, &fakeSessions{})
	options.PreferredModel = "reasoning"
	options.Models = &fakeModels{models: []domain.LLMConfig{
		{ID: "reasoning", Name: "Reasoning", Thinking: llm.ResolveThinkingCapability(llm.ModelRuntimeConfig{Provider: llm.ProviderAnthropic, Model: "claude-3-7-sonnet"})},
		{ID: "fixed", Name: "Fixed", Thinking: llm.ResolveThinkingCapability(llm.ModelRuntimeConfig{Model: "deepseek-r1"})},
		{ID: "toggle", Name: "Toggle", Thinking: llm.ResolveThinkingCapability(llm.ModelRuntimeConfig{Model: "mimo-v2.6-flash"})},
	}}
	h := newHarness(t, options)
	h.initialize()
	session := h.newSession(t.TempDir())
	find := func(options []sdk.SessionConfigOption) *sdk.SessionConfigOptionSelect {
		for _, option := range options {
			if option.Select != nil && option.Select.Id == "thinkingLevel" {
				return option.Select
			}
		}
		return nil
	}
	choices := find(session.ConfigOptions)
	if choices == nil || choices.Options.Ungrouped == nil {
		t.Fatal("missing thinking option")
	}
	var levels []string
	for _, choice := range *choices.Options.Ungrouped {
		levels = append(levels, string(choice.Value))
	}
	if !slices.Equal(levels, llm.EffortRank) {
		t.Fatalf("ACP options = %v", levels)
	}
	set := func(id sdk.SessionConfigId, value sdk.SessionConfigValueId) (sdk.SetSessionConfigOptionResponse, error) {
		return h.client.SetSessionConfigOption(t.Context(), sdk.SetSessionConfigOptionRequest{ValueId: &sdk.SetSessionConfigOptionValueId{
			SessionId: session.SessionId, ConfigId: id, Value: value,
		}})
	}
	for _, tc := range []struct{ input, want sdk.SessionConfigValueId }{{"minimal", "minimal"}, {"extra_high", "xhigh"}, {"ultra", "max"}} {
		response, err := set("thinkingLevel", tc.input)
		if err != nil || find(response.ConfigOptions) == nil || find(response.ConfigOptions).CurrentValue != tc.want {
			t.Fatalf("set %q failed: %+v %v", tc.input, response, err)
		}
	}
	response, err := set("model", "fixed")
	if err != nil || find(response.ConfigOptions) != nil {
		t.Fatalf("always-thinking model options: %+v %v", response, err)
	}
	if _, err := set("thinkingLevel", "max"); err == nil {
		t.Fatal("a fixed thinking model accepted a change")
	}
	response, err = set("model", "toggle")
	if err != nil || find(response.ConfigOptions) == nil || len(*find(response.ConfigOptions).Options.Ungrouped) != 2 {
		t.Fatalf("toggle model options: %+v %v", response, err)
	}
	response, err = set("thinkingLevel", "minimal")
	if err != nil || find(response.ConfigOptions).CurrentValue != "high" {
		t.Fatalf("toggle did not fit to on: %+v %v", response, err)
	}
}
