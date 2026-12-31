package chat

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"slimebot/internal/domain"
	contextsvc "slimebot/internal/services/context"
	skillsvc "slimebot/internal/services/skill"
	"slimebot/internal/tools"
	"slimebot/prompts"
)

// Keep the union of built-ins, including optional surfaces, independent of local settings.
// Review changes to tool_contracts.golden alongside intentional API changes.
func TestBuiltinToolContracts(t *testing.T) {
	defs := append(BuildToolDefs(), tools.BuildSpecialToolDefs(tools.SpecialToolOptions{
		IncludeRunSubagent: true, IncludePlanTools: true, Skills: []domain.Skill{{Enabled: true}},
	})...)
	defs = append(defs, contextReadToolDef())
	defs = append(defs, cooperativeDefs()...)
	data, err := os.ReadFile("tool_contracts.golden")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	for _, def := range defs {
		schema, ok := want[def.Name]
		if !ok {
			t.Errorf("unexpected or duplicate tool %q", def.Name)
			continue
		}
		delete(want, def.Name)
		if strings.TrimSpace(def.Description) == "" {
			t.Errorf("%s: missing description", def.Name)
		}
		raw, err := json.Marshal(def.Parameters)
		if err != nil {
			t.Fatal(err)
		}
		var got any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		stripSchemaDescriptions(got)
		if !reflect.DeepEqual(got, schema) {
			t.Errorf("%s schema changed\ngot  %v\nwant %v", def.Name, got, schema)
		}
	}
	for name := range want {
		t.Errorf("missing tool %q", name)
	}
}

func stripSchemaDescriptions(value any) {
	switch x := value.(type) {
	case map[string]any:
		// A parameter named "description" has an object schema and must survive.
		if _, ok := x["description"].(string); ok {
			delete(x, "description")
		}
		for _, v := range x {
			stripSchemaDescriptions(v)
		}
	case []any:
		for _, v := range x {
			stripSchemaDescriptions(v)
		}
	}
}

// Same fixture as the 2.8.4 baseline: root tools with plan and context_read,
// built-in skill only, no optional services, workspace, history or MCP.
func TestBuiltinContextBudget(t *testing.T) {
	root := t.TempDir()
	runtime := skillsvc.NewSkillRuntimeServiceWithOptions(skillsvc.NewFileSystemSkillStore(root), root, skillsvc.SkillRuntimeOptions{IncludeBuiltin: true})
	defs, _, _, err := NewAgentService(nil, nil, runtime).buildRuntimeToolDefs(t.Context(), nil, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	defs = append(defs, contextReadToolDef())
	defs = append(defs, tools.BuildPlanToolDefs()...)
	catalog, items, err := runtime.BuildLiveCatalogPrompt()
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 46 || len(items) != 1 || catalog == "" {
		t.Fatalf("unexpected fixture: %d tools, %d skills", len(defs), len(items))
	}
	system := contextsvc.EstimateText(strings.TrimSpace(prompts.SystemPrompt()))
	skills := contextsvc.EstimateText(catalog)
	toolTokens := contextsvc.Estimate(nil, defs) - contextsvc.Estimate(nil, nil)
	total := system + skills + toolTokens
	t.Logf("system=%d catalog=%d tools=%d total=%d (2.8.4: 14548)", system, skills, toolTokens, total)
	if total > 12500 {
		t.Errorf("built-in context grew to %d estimated tokens; review prompt and tool costs", total)
	}
}
