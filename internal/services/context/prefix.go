package contextsvc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"slimebot/internal/domain"
	llm "slimebot/internal/services/llm"
)

type PrefixOptions struct {
	WorkingDirectory, Surface, Style string
	Memory, Skills                   string
	UserMessageID                    string
	LoadedFrozen                     bool
	PlanMode                         bool
	PlanGuidance                     string
	Rebuild                          func(context.Context) ([]llm.ChatMessage, error)
}

type prefixMeta struct {
	WorkingDirectory string
	Surface          string
	StyleHash        string
	MemoryHash       string
	SkillsHash       string
	PlanMode         bool
}

type frozenMessage struct {
	llm.ChatMessage
	ContextLayer string `json:"contextLayer,omitempty"`
}

// FrozenPrefix reuses a snapshot only while its workspace and stable system prompt match.
func FrozenPrefix(h domain.ContextHead, workingDirectory, stableSystemPrompt string) ([]llm.ChatMessage, bool) {
	var meta prefixMeta
	var frozen []frozenMessage
	if json.Unmarshal([]byte(h.PrefixMetaJSON), &meta) != nil || meta.WorkingDirectory != workingDirectory ||
		json.Unmarshal([]byte(h.FrozenPrefixJSON), &frozen) != nil || len(frozen) == 0 {
		return nil, false
	}
	prefix := make([]llm.ChatMessage, 0, len(frozen))
	for _, m := range frozen {
		m.ChatMessage.ContextLayer = m.ContextLayer
		prefix = append(prefix, m.ChatMessage)
	}
	if getPrefixLayer(prefix, "system") != stableSystemPrompt {
		return nil, false
	}
	return prefix, true
}

func FrozenPrefixSurface(h domain.ContextHead) string {
	var meta prefixMeta
	_ = json.Unmarshal([]byte(h.PrefixMetaJSON), &meta)
	return meta.Surface
}

func (s *Service) Head(ctx context.Context, scope string) (domain.ContextHead, error) {
	return s.store.GetContextHead(ctx, scope)
}

func (o PrefixOptions) metadata() prefixMeta {
	return prefixMeta{WorkingDirectory: o.WorkingDirectory, Surface: o.Surface, StyleHash: digest(o.Style),
		MemoryHash: digest(o.Memory), SkillsHash: digest(o.Skills), PlanMode: o.PlanMode}
}

func encodePrefix(prefix []llm.ChatMessage, meta prefixMeta, head domain.ContextHead, reset bool) domain.ContextPrefixUpdate {
	var prefixJSON []byte
	if reset {
		frozen := make([]frozenMessage, 0, len(prefix))
		for _, m := range prefix {
			frozen = append(frozen, frozenMessage{ChatMessage: m, ContextLayer: m.ContextLayer})
		}
		prefixJSON, _ = json.Marshal(frozen)
	}
	metaJSON, _ := json.Marshal(meta)
	return domain.ContextPrefixUpdate{HistoryRevision: head.HistoryRevision, ProjectionRevision: head.ProjectionRevision,
		FrozenPrefixJSON: string(prefixJSON), PrefixMetaJSON: string(metaJSON), ResetCache: reset}
}

func preparePrefix(head domain.ContextHead, live []llm.ChatMessage, options PrefixOptions, seeds []domain.ContextSeed) ([]llm.ChatMessage, []domain.ContextSeed, []domain.ContextPrefixUpdate) {
	frozen, reused := FrozenPrefix(head, options.WorkingDirectory, getPrefixLayer(live, "system"))
	if !reused {
		frozen = live
	}
	if options.UserMessageID == "" {
		return frozen, seeds, nil
	}
	var previous prefixMeta
	_ = json.Unmarshal([]byte(head.PrefixMetaJSON), &previous)
	current := options.metadata()
	var notes []string
	if reused && previous.MemoryHash != current.MemoryHash {
		content := options.Memory
		if content == "" {
			content = "(empty)"
		}
		notes = append(notes, "Current memory replaces the previous memory snapshot:\n"+content)
	}
	if reused && previous.SkillsHash != current.SkillsHash {
		content := options.Skills
		if content == "" {
			content = "(no enabled skills)"
		}
		notes = append(notes, "Current enabled skills replace the previous skill catalog:\n"+content)
	}
	if reused && previous.StyleHash != current.StyleHash {
		notes = append(notes, "Current response style:\n"+options.Style)
	}
	if options.PlanMode != previous.PlanMode || (options.PlanMode && !reused) {
		note := "Plan mode has ended. Follow the current request and normal tool approval rules."
		if options.PlanMode {
			note = options.PlanGuidance
		}
		notes = append(notes, note)
	}
	if len(notes) > 0 {
		seeds = slices.Clone(seeds)
		note := "<runtime_delta>\n" + strings.Join(notes, "\n\n") + "\n</runtime_delta>"
		for i, seed := range seeds {
			if seed.MessageID == options.UserMessageID && len(seed.Messages) == 1 {
				seeds[i].Messages = []llm.ChatMessage{WithRuntimeNote(seed.Messages[0], note)}
				break
			}
		}
	}
	update := encodePrefix(frozen, current, head, !reused)
	update.UserMessageID = options.UserMessageID
	if reused {
		if update.PrefixMetaJSON == head.PrefixMetaJSON {
			update.PrefixMetaJSON = ""
		}
	} else if anchor := readCacheClock(head.CacheStateJSON).Anchor; anchor != nil {
		// A prefix refresh invalidates provider cache warmth. Its measured usage
		// still applies when the request route and projected history match.
		state, _ := json.Marshal(PromptCacheClock{Anchor: anchor})
		update.CacheStateJSON = string(state)
	}
	return frozen, seeds, []domain.ContextPrefixUpdate{update}
}

func WithRuntimeNote(message llm.ChatMessage, note string) llm.ChatMessage {
	message.Content += "\n\n" + note
	if len(message.ContentParts) > 0 {
		message.ContentParts = append(slices.Clone(message.ContentParts), llm.ChatMessageContentPart{
			Type: llm.ChatMessageContentPartTypeText, Text: note,
		})
	}
	return message
}

func getPrefixLayer(prefix []llm.ChatMessage, layer string) string {
	for _, m := range prefix {
		if m.ContextLayer == layer {
			return m.Content
		}
	}
	return ""
}

func (r *Run) checkpointPrefix(ctx context.Context) ([]llm.ChatMessage, []domain.ContextPrefixUpdate, error) {
	if r.prefixOptions.Rebuild == nil {
		return r.prefix, nil, nil
	}
	prefix, err := r.prefixOptions.Rebuild(ctx)
	if err != nil {
		return nil, nil, err
	}
	options := r.prefixOptions
	options.Memory = getPrefixLayer(prefix, "memory")
	options.Skills = getPrefixLayer(prefix, "skill_catalog")
	meta := options.metadata()
	// Maintenance has no new user message and retains the last requested mode.
	if options.UserMessageID == "" {
		var previous prefixMeta
		_ = json.Unmarshal([]byte(r.snapshot.Head.PrefixMetaJSON), &previous)
		meta.PlanMode = previous.PlanMode
	}
	return prefix, []domain.ContextPrefixUpdate{encodePrefix(prefix, meta, r.snapshot.Head, true)}, nil
}

// PinTools keeps existing slots, including temporarily unavailable tools. Admission
// checks receive the unavailable names separately, so a pinned schema gives no authority.
func (r *Run) PinTools(live []llm.ToolDef) ([]llm.ToolDef, map[string]bool) {
	var pinned []llm.ToolDef
	decoder := json.NewDecoder(strings.NewReader(r.snapshot.Head.PinnedToolsJSON))
	decoder.UseNumber()
	if decoder.Decode(&pinned) != nil || len(pinned) == 0 {
		return live, nil
	}
	liveByName := make(map[string]llm.ToolDef, len(live))
	for _, def := range live {
		liveByName[def.Name] = def
	}
	seen := make(map[string]bool, len(pinned))
	unavailable := make(map[string]bool)
	for i, def := range pinned {
		seen[def.Name] = true
		if current, ok := liveByName[def.Name]; ok {
			pinned[i] = current
		} else {
			unavailable[def.Name] = true
		}
	}
	for _, def := range live {
		if !seen[def.Name] {
			pinned = append(pinned, def)
		}
	}
	return pinned, unavailable
}

func digest(s string) string {
	hash := sha256.Sum256([]byte(s))
	return hex.EncodeToString(hash[:])
}
