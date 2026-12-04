package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltinSlimeBotSkillIsHiddenAndAlwaysEnabled(t *testing.T) {
	root := t.TempDir()
	runtime := NewSkillRuntimeServiceWithOptions(NewFileSystemSkillStore(root), root, SkillRuntimeOptions{IncludeBuiltin: true})
	if err := saveSkillState(runtime.statePath, map[string]bool{slimeBotSkillID: false}); err != nil {
		t.Fatal(err)
	}
	visible, err := runtime.ListSkills()
	if err != nil || len(visible) != 0 {
		t.Fatalf("visible = %+v, err = %v", visible, err)
	}
	items, err := runtime.ListRuntimeSkills()
	if err != nil || len(items) != 1 || !items[0].Hidden || !items[0].Enabled {
		t.Fatalf("model skills = %+v, err = %v", items, err)
	}
	catalog, skills, err := runtime.BuildCatalogPrompt()
	if err != nil || len(skills) != 1 || !skills[0].ReadOnly || !strings.Contains(catalog, slimeBotSkillID) || !strings.Contains(runtime.ToolCacheKey(), slimeBotSkillID) {
		t.Fatalf("catalog = %q, skills = %+v, err = %v", catalog, skills, err)
	}
	loaded := map[string]struct{}{}
	content, already, err := runtime.ActivateSkill(slimeBotSkillID, loaded)
	if err != nil || already || !strings.Contains(content, "slimebot update --check") || strings.Contains(content, "Skill directory:") || !strings.Contains(content, "<skill_resources>") {
		t.Fatalf("activation = %q, %v, %v", content, already, err)
	}
	if _, already, err := runtime.ActivateSkill(slimeBotSkillID, loaded); err != nil || !already {
		t.Fatalf("repeated activation = %v, %v", already, err)
	}
	if err := runtime.DeleteSkillByID(slimeBotSkillID); err == nil {
		t.Fatal("built-in skill can be deleted")
	}
	if err := runtime.SetSkillEnabled(slimeBotSkillID, false); err == nil {
		t.Fatal("built-in skill can be disabled")
	}
	for _, resource := range []string{"architecture", "storage-schema", "data-flows", "migration-import", "conversational-ops"} {
		path := "references/" + resource + ".md"
		body, err := runtime.ReadSkillResource(slimeBotSkillID, path)
		if err != nil || !strings.Contains(content, "<file>"+path+"</file>") || !strings.Contains(body, `path="`+path+`"`) || !strings.Contains(body, "\n# ") {
			t.Fatalf("resource %s: %q, %v", path, body, err)
		}
	}
	for _, path := range []string{"", " ", "references/../SKILL.md", "/references/storage-schema.md", `references\storage-schema.md`, "C:/private", "SKILL.md", "references/missing.md"} {
		if _, err := runtime.ReadSkillResource(slimeBotSkillID, path); err == nil {
			t.Errorf("accepted resource path %q", path)
		}
	}
}

func TestReadFilesystemSkillResourceStaysWithinRoot(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "alpha")
	if err := os.MkdirAll(filepath.Join(dir, "references"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(dir, "SKILL.md"):               "---\nname: alpha\ndescription: Alpha skill\n---\nBody",
		filepath.Join(dir, "references", "notes.md"): "reference body",
		filepath.Join(root, "outside.md"):            "outside body",
	} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	runtime := NewSkillRuntimeService(NewFileSystemSkillStore(root), root)
	body, err := runtime.ReadSkillResource("alpha", "references/notes.md")
	if err != nil || !strings.Contains(body, "reference body") {
		t.Fatalf("resource = %q, %v", body, err)
	}
	if _, err := runtime.ReadSkillResource("alpha", "../outside.md"); err == nil {
		t.Fatal("read outside the skill directory")
	}
	t.Run("symlink", func(t *testing.T) {
		if err := os.Symlink(filepath.Join(root, "outside.md"), filepath.Join(dir, "escape.md")); err != nil {
			t.Skipf("cannot create test symlink: %v", err)
		}
		if _, err := runtime.ReadSkillResource("alpha", "escape.md"); err == nil {
			t.Fatal("followed a symlink outside the skill directory")
		}
	})
}
