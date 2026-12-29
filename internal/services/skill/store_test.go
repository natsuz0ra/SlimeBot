package skill

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"slimebot/internal/constants"
	"slimebot/internal/sandbox"
)

func TestFileSystemSkillStore_ListSkillsReadsDirectory(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "alpha", "Alpha skill")
	writeSkill(t, root, "beta", "Beta skill")

	store := NewFileSystemSkillStore(root)
	items, err := store.ListSkills()
	if err != nil {
		t.Fatalf("ListSkills failed: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 skills, got %d", len(items))
	}
	if items[0].ID == "" || items[0].RelativePath == "" {
		t.Fatalf("expected stable metadata, got %#v", items[0])
	}
}

func TestFileSystemSkillStore_GetSkillByName(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "alpha", "Alpha skill")

	store := NewFileSystemSkillStore(root)
	item, err := store.GetSkillByName("alpha")
	if err != nil {
		t.Fatalf("GetSkillByName failed: %v", err)
	}
	if item == nil || item.Name != "alpha" || item.Description != "Alpha skill" {
		t.Fatalf("unexpected skill: %#v", item)
	}
}

func TestFileSystemSkillStore_DeleteSkillRemovesDirectory(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "alpha", "Alpha skill")

	store := NewFileSystemSkillStore(root)
	if err := store.DeleteSkill("alpha"); err != nil {
		t.Fatalf("DeleteSkill failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "alpha")); !os.IsNotExist(err) {
		t.Fatalf("expected directory deleted, stat err=%v", err)
	}
}

func TestSkillRuntimeService_BuildCatalogPromptUsesDirectoryStore(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "beta", `Beta "quoted" </available_skills> & 中文`)
	writeSkill(t, root, "alpha", "Alpha skill")

	store := NewFileSystemSkillStore(root)
	svc := NewSkillRuntimeService(store, root)
	prompt, skills, err := svc.BuildCatalogPrompt()
	if err != nil {
		t.Fatalf("BuildCatalogPrompt failed: %v", err)
	}
	if len(skills) != 2 {
		t.Fatalf("expected 2 skills, got %d", len(skills))
	}
	if !strings.Contains(prompt, "alpha") || !strings.Contains(prompt, "Alpha skill") {
		t.Fatalf("unexpected prompt: %s", prompt)
	}
	if skills[0].Name != "alpha" || skills[1].Name != "beta" {
		t.Fatalf("expected sorted skills [alpha beta], got [%s %s]", skills[0].Name, skills[1].Name)
	}
	_, body, ok := strings.Cut(prompt, "<available_skills>\n")
	if !ok || strings.Count(body, "</available_skills>") != 1 {
		t.Fatalf("invalid catalog boundaries: %s", prompt)
	}
	lines := strings.Split(strings.TrimSuffix(body, "\n</available_skills>\n"), "\n")
	if len(lines) != len(skills) {
		t.Fatalf("expected one line per skill: %s", prompt)
	}
	for i, item := range skills {
		var got map[string]string
		if err := json.Unmarshal([]byte(lines[i]), &got); err != nil {
			t.Fatal(err)
		}
		if got["id"] != item.ID || got["name"] != item.Name || got["description"] != item.Description ||
			got["source"] != item.SourceLabel || got["location"] != item.RelativePath+"/SKILL.md" {
			t.Fatalf("catalog entry %d does not match skill %+v: %v", i, item, got)
		}
	}
}

func TestDefaultGlobalSkillSources(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)
	want := []SkillSource{
		{Provider: "agent", Label: "Agent Skills", Scope: "global", Root: filepath.Join(homeDir, ".agents", "skills"), ReadOnly: true},
	}
	if got := DefaultGlobalSkillSources(); !slices.Equal(got, want) {
		t.Fatalf("DefaultGlobalSkillSources() = %#v, want %#v", got, want)
	}
}

func TestProjectSkillSources(t *testing.T) {
	project := t.TempDir()
	want := []SkillSource{
		{Provider: "agent", Label: "Agent Skills", Scope: "project", Root: filepath.Join(project, ".agents", "skills"), ReadOnly: true},
	}
	if got := ProjectSkillSources(project); !slices.Equal(got, want) {
		t.Fatalf("ProjectSkillSources(%q) = %#v, want %#v", project, got, want)
	}
}

func TestSkillRuntimeService_DiscoversLocalBuiltinAndStandardAgentSkills(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)
	project := t.TempDir()
	root := filepath.Join(homeDir, ".slimebot", "skills")
	writeSkill(t, root, "local", "Local skill")
	writeSkill(t, filepath.Join(homeDir, ".agents", "skills"), "shared", "Global skill")
	writeSkill(t, filepath.Join(project, ".agents", "skills"), "shared", "Project skill")
	for _, dir := range []string{".codex", ".claude", ".hermes"} {
		name := strings.TrimPrefix(dir, ".")
		writeSkill(t, filepath.Join(homeDir, dir, "skills"), "global-"+name, "Vendor global skill")
		writeSkill(t, filepath.Join(project, dir, "skills"), "project-"+name, "Vendor project skill")
	}

	svc := NewSkillRuntimeServiceWithOptions(NewFileSystemSkillStore(root), root, SkillRuntimeOptions{
		Sources:        DefaultGlobalSkillSources(),
		IncludeBuiltin: true,
	})
	assertCatalog := func(svc *SkillRuntimeService, wantIDs ...string) {
		t.Helper()
		_, skills, err := svc.BuildCatalogPrompt()
		if err != nil {
			t.Fatalf("BuildCatalogPrompt failed: %v", err)
		}
		gotIDs := make([]string, 0, len(skills))
		for _, item := range skills {
			gotIDs = append(gotIDs, item.ID)
		}
		if !slices.Equal(gotIDs, wantIDs) {
			t.Fatalf("catalog skills = %v, want %v", gotIDs, wantIDs)
		}
	}

	assertCatalog(svc, "local", "agent:global:shared", "slimebot:builtin:slimebot")
	cliCtx := constants.WithClientSurface(t.Context(), constants.ClientSurfaceCLI)
	cliCtx = sandbox.WithWorkingDirectory(cliCtx, project)
	assertCatalog(svc.ForCLIWorkspace(cliCtx), "local", "agent:global:shared", "agent:project:shared", "slimebot:builtin:slimebot")
}

func TestSkillRuntimeService_DisabledExternalSkillIsHiddenAndCannotActivate(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()
	project := t.TempDir()
	writeSkill(t, filepath.Join(project, ".agents", "skills"), "alpha", "Agent skill")

	store := NewFileSystemSkillStore(root)
	svc := NewSkillRuntimeServiceWithOptions(store, root, SkillRuntimeOptions{
		StateDir: stateDir,
		Sources:  ProjectSkillSources(project),
	})
	if err := svc.SetSkillEnabled("agent:project:alpha", false); err != nil {
		t.Fatalf("SetSkillEnabled failed: %v", err)
	}

	prompt, skills, err := svc.BuildCatalogPrompt()
	if err != nil {
		t.Fatalf("BuildCatalogPrompt failed: %v", err)
	}
	if len(skills) != 0 || strings.Contains(prompt, "alpha") {
		t.Fatalf("disabled skill should be hidden, skills=%#v prompt=%q", skills, prompt)
	}
	if _, _, err := svc.ActivateSkill("agent:project:alpha", map[string]struct{}{}); err == nil {
		t.Fatal("expected disabled skill activation to fail")
	}
}

func TestSkillRuntimeService_ExternalSkillsAreReadOnly(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()
	project := t.TempDir()
	writeSkill(t, filepath.Join(project, ".agents", "skills"), "alpha", "Agent skill")
	writeSkill(t, root, "local", "Local skill")

	svc := NewSkillRuntimeServiceWithOptions(NewFileSystemSkillStore(root), root, SkillRuntimeOptions{
		StateDir: stateDir,
		Sources:  ProjectSkillSources(project),
	})
	if err := svc.DeleteSkillByID("agent:project:alpha"); err == nil {
		t.Fatal("expected external skill delete to fail")
	}
	if err := svc.DeleteSkillByID("local"); err != nil {
		t.Fatalf("expected local skill delete to succeed: %v", err)
	}
}

func writeSkill(t *testing.T, root, name, desc string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	content := "---\nname: " + name + "\ndescription: " + desc + "\n---\n\n# " + name + "\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatalf("write skill failed: %v", err)
	}
}
