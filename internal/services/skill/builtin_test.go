package skill

import (
	"strings"
	"testing"
)

func TestBuiltinSlimeBotSkillIsDiscoverableAndCanBeDisabled(t *testing.T) {
	root := t.TempDir()
	runtime := NewSkillRuntimeServiceWithOptions(NewFileSystemSkillStore(root), root, SkillRuntimeOptions{IncludeBuiltin: true})
	catalog, skills, err := runtime.BuildCatalogPrompt()
	if err != nil || len(skills) != 1 || !skills[0].ReadOnly || !strings.Contains(catalog, slimeBotSkillID) {
		t.Fatalf("catalog = %q, skills = %+v, err = %v", catalog, skills, err)
	}
	loaded := map[string]struct{}{}
	content, already, err := runtime.ActivateSkill(slimeBotSkillID, loaded)
	if err != nil || already || !strings.Contains(content, "slimebot update --check") || strings.Contains(content, "Skill directory:") {
		t.Fatalf("activation = %q, %v, %v", content, already, err)
	}
	if _, already, err := runtime.ActivateSkill(slimeBotSkillID, loaded); err != nil || !already {
		t.Fatalf("repeated activation = %v, %v", already, err)
	}
	if err := runtime.DeleteSkillByID(slimeBotSkillID); err == nil {
		t.Fatal("built-in skill can be deleted")
	}
	if err := runtime.SetSkillEnabled(slimeBotSkillID, false); err != nil {
		t.Fatal(err)
	}
	catalog, skills, err = runtime.BuildCatalogPrompt()
	if err != nil || len(skills) != 0 || catalog != "" || runtime.ToolCacheKey() != "" {
		t.Fatalf("disabled catalog = %q, skills = %+v, err = %v", catalog, skills, err)
	}
	if _, _, err := runtime.ActivateSkill(slimeBotSkillID, map[string]struct{}{}); err == nil {
		t.Fatal("disabled built-in skill can be activated")
	}
}
