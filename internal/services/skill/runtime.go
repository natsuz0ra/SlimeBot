package skill

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/sandbox"
)

// SkillRuntimeService manages skill directory injection, activation, and runtime deletion.
type SkillRuntimeService struct {
	store          domain.SkillStore
	skillsRootAbs  string
	statePath      string
	stateMu        *sync.Mutex
	includeBuiltin bool
	sourcesMu      sync.RWMutex
	sources        []SkillSource
	catalogMu      sync.RWMutex
	cachedPrompt   string
	cachedSkills   []domain.Skill
	cacheUntil     time.Time
}

const catalogCacheTTL = 30 * time.Second

// NewSkillRuntimeService creates a skill runtime service.
func NewSkillRuntimeService(store domain.SkillStore, skillsRoot string) *SkillRuntimeService {
	return NewSkillRuntimeServiceWithOptions(store, skillsRoot, SkillRuntimeOptions{})
}

// NewSkillRuntimeServiceWithOptions creates a skill runtime service with external discovery sources.
func NewSkillRuntimeServiceWithOptions(store domain.SkillStore, skillsRoot string, opts SkillRuntimeOptions) *SkillRuntimeService {
	absRoot, _ := filepath.Abs(strings.TrimSpace(skillsRoot))
	stateDir := strings.TrimSpace(opts.StateDir)
	if stateDir == "" {
		stateDir = absRoot
	}
	stateDirAbs, _ := filepath.Abs(stateDir)
	return &SkillRuntimeService{
		store:          store,
		skillsRootAbs:  absRoot,
		statePath:      filepath.Join(stateDirAbs, externalSkillStateFilename),
		stateMu:        &sync.Mutex{},
		includeBuiltin: opts.IncludeBuiltin,
		sources:        cloneSources(opts.Sources),
	}
}

// ForCLIWorkspace scopes project skill discovery to the authenticated CLI workspace.
func (s *SkillRuntimeService) ForCLIWorkspace(ctx context.Context) *SkillRuntimeService {
	if s == nil || constants.ClientSurfaceFromContext(ctx) != constants.ClientSurfaceCLI {
		return s
	}
	dir := sandbox.WorkingDirectoryFromContext(ctx)
	project := ProjectSkillSources(dir)
	if len(project) == 0 {
		return s
	}
	s.sourcesMu.RLock()
	sources := make([]SkillSource, 0, len(s.sources)+len(project))
	for _, source := range s.sources {
		if source.Scope != "project" {
			sources = append(sources, source)
		}
	}
	s.sourcesMu.RUnlock()
	return &SkillRuntimeService{
		store: s.store, skillsRootAbs: s.skillsRootAbs, statePath: s.statePath, stateMu: s.stateMu,
		includeBuiltin: s.includeBuiltin, sources: append(sources, project...),
	}
}

// SetSources replaces external skill discovery sources and clears the catalog cache.
func (s *SkillRuntimeService) SetSources(sources []SkillSource) {
	s.sourcesMu.Lock()
	s.sources = cloneSources(sources)
	s.sourcesMu.Unlock()
	s.clearCatalogCache()
}

// AddSources appends external skill discovery sources and clears the catalog cache.
func (s *SkillRuntimeService) AddSources(sources []SkillSource) {
	s.sourcesMu.Lock()
	s.sources = cloneSources(append(s.sources, sources...))
	s.sourcesMu.Unlock()
	s.clearCatalogCache()
}

// ListSkills returns visible skills, including disabled external skills for UI management.
func (s *SkillRuntimeService) ListSkills() ([]domain.Skill, error) {
	items, err := s.ListRuntimeSkills()
	if err != nil {
		return nil, err
	}
	visible := items[:0]
	for _, item := range items {
		if !item.Hidden {
			visible = append(visible, item)
		}
	}
	return visible, nil
}

// ListRuntimeSkills also includes built-in skills reserved for the model.
func (s *SkillRuntimeService) ListRuntimeSkills() ([]domain.Skill, error) {
	items, err := s.listAllSkills()
	if err != nil {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Name == items[j].Name {
			return items[i].ID < items[j].ID
		}
		return items[i].Name < items[j].Name
	})
	return items, nil
}

func (s *SkillRuntimeService) listAllSkills() ([]domain.Skill, error) {
	localItems, err := s.store.ListSkills()
	if err != nil {
		return nil, err
	}
	items := make([]domain.Skill, 0, len(localItems))
	for _, item := range localItems {
		items = append(items, markLocalSkill(item))
	}

	s.stateMu.Lock()
	state, err := loadSkillState(s.statePath)
	s.stateMu.Unlock()
	if err != nil {
		return nil, err
	}
	if s.includeBuiltin {
		item, err := slimeBotHelpSkill()
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	s.sourcesMu.RLock()
	sources := cloneSources(s.sources)
	s.sourcesMu.RUnlock()
	for _, source := range sources {
		discovered, err := discoverSourceSkills(source, state)
		if err != nil {
			return nil, err
		}
		items = append(items, discovered...)
	}
	return items, nil
}

func (s *SkillRuntimeService) enabledSkills() ([]domain.Skill, error) {
	items, err := s.ListRuntimeSkills()
	if err != nil {
		return nil, err
	}
	enabled := items[:0]
	for _, item := range items {
		if item.Enabled {
			enabled = append(enabled, item)
		}
	}
	return enabled, nil
}

// BuildCatalogPrompt builds the skill catalog text for model context.
func (s *SkillRuntimeService) BuildCatalogPrompt() (string, []domain.Skill, error) {
	s.catalogMu.RLock()
	if time.Now().Before(s.cacheUntil) {
		prompt := s.cachedPrompt
		items := make([]domain.Skill, len(s.cachedSkills))
		copy(items, s.cachedSkills)
		s.catalogMu.RUnlock()
		return prompt, items, nil
	}
	s.catalogMu.RUnlock()

	return s.BuildLiveCatalogPrompt()
}

// BuildLiveCatalogPrompt also picks up edits made outside SlimeBot between turns.
func (s *SkillRuntimeService) BuildLiveCatalogPrompt() (string, []domain.Skill, error) {
	items, err := s.enabledSkills()
	if err != nil {
		return "", nil, err
	}
	if len(items) == 0 {
		s.catalogMu.Lock()
		s.cachedPrompt = ""
		s.cachedSkills = nil
		s.cacheUntil = time.Now().Add(catalogCacheTTL)
		s.catalogMu.Unlock()
		return "", items, nil
	}

	var b strings.Builder
	b.WriteString("## available_skills\n")
	b.WriteString("The following skills provide specialized capabilities. When a task matches the description, call `activate_skill` by name to load full instructions before execution.\n")
	b.WriteString("If a skill references relative paths (for example, scripts/ or references/), they are relative to the skill directory.\n\n")
	b.WriteString("<available_skills>\n")
	for _, item := range items {
		b.WriteString("  <skill>\n")
		b.WriteString("    <name>" + escapeXML(item.ID) + "</name>\n")
		b.WriteString("    <display_name>" + escapeXML(item.Name) + "</display_name>\n")
		b.WriteString("    <description>" + escapeXML(item.Description) + "</description>\n")
		b.WriteString("    <source>" + escapeXML(item.SourceLabel) + "</source>\n")
		if item.RelativePath != "" {
			b.WriteString("    <location>" + escapeXML(item.RelativePath) + "/SKILL.md</location>\n")
		}
		b.WriteString("  </skill>\n")
	}
	b.WriteString("</available_skills>\n")
	prompt := b.String()

	s.catalogMu.Lock()
	s.cachedPrompt = prompt
	s.cachedSkills = make([]domain.Skill, len(items))
	copy(s.cachedSkills, items)
	s.cacheUntil = time.Now().Add(catalogCacheTTL)
	s.catalogMu.Unlock()

	return prompt, items, nil
}

// ToolCacheKey returns a content-based key for skill tool definition caching.
func (s *SkillRuntimeService) ToolCacheKey() string {
	items, err := s.enabledSkills()
	if err != nil {
		return "skills:error"
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		hash := "unreadable"
		if raw, _, err := s.readSkillMarkdown(item); err == nil {
			sum := sha256.Sum256(raw)
			hash = hex.EncodeToString(sum[:])
		}
		parts = append(parts, item.ID+":"+hash)
	}
	sort.Strings(parts)
	return strings.Join(parts, "|")
}

// ActivateSkill loads SKILL.md by name and marks the skill active for this session.
func (s *SkillRuntimeService) ActivateSkill(name string, activated map[string]struct{}) (string, bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", false, fmt.Errorf("skill name cannot be empty")
	}
	if _, ok := activated[name]; ok {
		return fmt.Sprintf("<skill_content name=\"%s\">\nThis skill is already activated in the current session.\n</skill_content>", escapeXML(name)), true, nil
	}

	item, err := s.findEnabledSkill(name)
	if err != nil {
		return "", false, err
	}
	if item == nil {
		return "", false, fmt.Errorf("skill not found: %s", name)
	}

	raw, skillDir, err := s.readSkillMarkdown(*item)
	if err != nil {
		return "", false, fmt.Errorf("failed to read SKILL.md: %w", err)
	}

	body, err := stripFrontmatter(string(raw))
	if err != nil {
		return "", false, err
	}
	var b strings.Builder
	contentHash := sha256.Sum256(raw)
	b.WriteString("<skill_content name=\"" + escapeXML(item.ID) + "\" display_name=\"" + escapeXML(item.Name) + "\" content_hash=\"" + hex.EncodeToString(contentHash[:]) + "\">\n")
	b.WriteString(body)
	if item.ID == slimeBotSkillID {
		files, err := slimeBotSkillResources()
		if err != nil {
			return "", false, err
		}
		b.WriteString("\n\nLoad a listed file using activate_skill with the resource parameter. These references are embedded and work without workspace file access.\n")
		appendSkillResourceList(&b, files)
	} else if err := appendSkillResources(&b, skillDir); err != nil {
		return "", false, err
	}
	b.WriteString("</skill_content>")

	if activated != nil {
		activated[item.ID] = struct{}{}
	}
	return b.String(), false, nil
}

func (s *SkillRuntimeService) readSkillMarkdown(item domain.Skill) ([]byte, string, error) {
	if item.ID == slimeBotSkillID {
		raw, err := slimeBotSkillFS.ReadFile(slimeBotSkillDir + "SKILL.md")
		return raw, "", err
	}
	dir, err := s.resolveSkillDir(item)
	if err != nil {
		return nil, "", err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	return raw, dir, err
}

func appendSkillResources(b *strings.Builder, dir string) error {
	files, err := listSkillResourceFiles(dir)
	if err != nil {
		return fmt.Errorf("failed to read skill resources: %w", err)
	}
	b.WriteString("\n\nSkill directory: " + filepath.ToSlash(dir) + "\n")
	b.WriteString("Relative paths in this skill are relative to the skill directory.\n")
	appendSkillResourceList(b, files)
	return nil
}

func appendSkillResourceList(b *strings.Builder, files []string) {
	if len(files) == 0 {
		return
	}
	b.WriteString("\n<skill_resources>\n")
	for _, file := range files {
		b.WriteString("  <file>" + escapeXML(file) + "</file>\n")
	}
	if len(files) >= constants.MaxSkillResourcesShown {
		b.WriteString("  <note>Resource list truncated</note>\n")
	}
	b.WriteString("</skill_resources>\n")
}

// ReadSkillResource reads a relative resource independently of the activation set.
func (s *SkillRuntimeService) ReadSkillResource(name, resource string) (string, error) {
	if strings.TrimSpace(resource) == "" || !fs.ValidPath(resource) || resource == "." || strings.ContainsAny(resource, "\\:\x00") {
		return "", fmt.Errorf("invalid skill resource path")
	}
	item, err := s.findEnabledSkill(strings.TrimSpace(name))
	if err != nil {
		return "", err
	}
	if item == nil {
		return "", fmt.Errorf("skill not found: %s", name)
	}
	var raw []byte
	if item.ID == slimeBotSkillID {
		if !strings.HasPrefix(resource, "references/") {
			return "", fmt.Errorf("built-in skill resources are in references/")
		}
		raw, err = slimeBotSkillFS.ReadFile(slimeBotSkillDir + resource)
	} else {
		raw, err = s.readFilesystemResource(*item, resource)
	}
	if err != nil {
		return "", fmt.Errorf("failed to read skill resource: %w", err)
	}
	return fmt.Sprintf("<skill_resource name=\"%s\" path=\"%s\">\n%s\n</skill_resource>", escapeXML(item.ID), escapeXML(resource), strings.TrimSpace(string(raw))), nil
}

func (s *SkillRuntimeService) readFilesystemResource(item domain.Skill, resource string) ([]byte, error) {
	dir, err := s.resolveSkillDir(item)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	path := filepath.FromSlash(resource)
	info, err := root.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("skill resource must be a regular file")
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, constants.MaxSkillSingleFileSize+1))
	if len(raw) > constants.MaxSkillSingleFileSize {
		return nil, fmt.Errorf("skill resource exceeds the maximum file size")
	}
	return raw, err
}

// DeleteSkillByID removes the skill directory and clears runtime cache.
func (s *SkillRuntimeService) DeleteSkillByID(id string) error {
	id = strings.TrimSpace(id)
	if id == slimeBotSkillID {
		return fmt.Errorf("the internal SlimeBot skill cannot be deleted")
	}
	item, err := s.findSkill(id)
	if err != nil {
		return err
	}
	if item != nil && item.ReadOnly {
		return fmt.Errorf("skill %s is read-only and cannot be deleted from SlimeBot", id)
	}
	if err := s.store.DeleteSkill(id); err != nil {
		return err
	}
	s.clearCatalogCache()
	return nil
}

// resolveSkillDir resolves the skill directory from stored paths and checks traversal safety.
func (s *SkillRuntimeService) resolveSkillDir(item domain.Skill) (string, error) {
	if item.ReadOnly {
		dir := strings.TrimSpace(item.AbsolutePath)
		if dir == "" {
			dir = filepath.FromSlash(strings.TrimSpace(item.RelativePath))
		}
		if dir == "" {
			return "", fmt.Errorf("invalid skill path")
		}
		info, err := os.Stat(dir)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("skill path is not a directory")
		}
		return dir, nil
	}
	base := filepath.Clean(s.skillsRootAbs)
	candidate := filepath.Join(base, item.Name)
	if rel := strings.TrimSpace(item.RelativePath); rel != "" {
		rel = filepath.FromSlash(rel)
		if strings.Contains(rel, "..") {
			return "", fmt.Errorf("invalid skill path")
		}
		candidate = filepath.Join(filepath.Dir(base), rel)
	}
	if !isWithinRoot(filepath.Dir(base), candidate) {
		return "", fmt.Errorf("skill path is out of root")
	}
	return candidate, nil
}

// SetSkillEnabled updates the SlimeBot enabled flag for an external read-only skill.
func (s *SkillRuntimeService) SetSkillEnabled(id string, enabled bool) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("skill id cannot be empty")
	}
	if id == slimeBotSkillID {
		return fmt.Errorf("the internal SlimeBot skill is always enabled")
	}
	item, err := s.findSkill(id)
	if err != nil {
		return err
	}
	if item == nil {
		return fmt.Errorf("skill not found: %s", id)
	}
	if !item.ReadOnly {
		return fmt.Errorf("local SlimeBot skills cannot be disabled")
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	state, err := loadSkillState(s.statePath)
	if err != nil {
		return err
	}
	state[item.ID] = enabled
	if err := saveSkillState(s.statePath, state); err != nil {
		return err
	}
	s.clearCatalogCache()
	return nil
}

func (s *SkillRuntimeService) findEnabledSkill(nameOrID string) (*domain.Skill, error) {
	items, err := s.enabledSkills()
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.ID == nameOrID || (!item.ReadOnly && item.Name == nameOrID) {
			copy := item
			return &copy, nil
		}
	}
	return nil, nil
}

func (s *SkillRuntimeService) findSkill(id string) (*domain.Skill, error) {
	items, err := s.ListSkills()
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.ID == id || (!item.ReadOnly && item.Name == id) {
			copy := item
			return &copy, nil
		}
	}
	return nil, nil
}

func (s *SkillRuntimeService) clearCatalogCache() {
	s.catalogMu.Lock()
	s.cachedPrompt = ""
	s.cachedSkills = nil
	s.cacheUntil = time.Time{}
	s.catalogMu.Unlock()
}

// InvalidateCatalog is the shared invalidation entry for installs and learning writes.
func (s *SkillRuntimeService) InvalidateCatalog() { s.clearCatalogCache() }

// stripFrontmatter parses and strips YAML frontmatter from SKILL.md.
func stripFrontmatter(content string) (string, error) {
	text := strings.TrimPrefix(content, "\uFEFF")
	if !strings.HasPrefix(text, "---") {
		return "", fmt.Errorf("SKILL.md is missing frontmatter")
	}
	parts := strings.SplitN(text, "---", 3)
	if len(parts) < 3 {
		return "", fmt.Errorf("invalid SKILL.md frontmatter format")
	}
	body := strings.TrimSpace(parts[2])
	if body == "" {
		return "", fmt.Errorf("SKILL.md body is empty")
	}
	return body, nil
}

// escapeXML escapes skill content for safe embedding in XML-shaped prompts.
func escapeXML(s string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		"\"", "&quot;",
		"'", "&apos;",
	)
	return replacer.Replace(s)
}
