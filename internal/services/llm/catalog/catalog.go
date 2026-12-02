package catalog

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
)

type Entry struct {
	ID          string            `json:"id"`
	Alias       string            `json:"a,omitempty"`
	Family      string            `json:"f,omitempty"`
	ReleaseDate string            `json:"d,omitempty"`
	Canonical   string            `json:"c,omitempty"`
	Thinks      bool              `json:"r,omitempty"`
	Options     []ReasoningOption `json:"o,omitempty"`
	Temperature *bool             `json:"t,omitempty"`
	Interleaved json.RawMessage   `json:"i,omitempty"`
	Context     int               `json:"ctx,omitempty"`
	Input       int               `json:"in,omitempty"`
	Output      int               `json:"out,omitempty"`
}

type ReasoningOption struct {
	Type   string   `json:"t"`
	Values []string `json:"v,omitempty"`
	Min    *int     `json:"min,omitempty"`
	Max    *int     `json:"max,omitempty"`
}

func (e Entry) Option(kind string) ReasoningOption {
	for _, option := range e.Options {
		if option.Type == kind {
			return option
		}
	}
	return ReasoningOption{}
}

type Spec struct {
	Entry
	Provider  string
	Inherited bool
	// ToggleOff indicates that the provider verified a separate off switch.
	ToggleOff bool
}

type providerIndex struct {
	exact, normalized map[string]Entry
	families, kin     map[string][]Entry
}

type index struct {
	providers map[string]providerIndex
	byModel   map[string][]Spec
}

//go:embed bundled/catalog.json.gz
var snapshot []byte

var bundled = sync.OnceValue(func() index {
	r, err := gzip.NewReader(bytes.NewReader(snapshot))
	if err != nil {
		panic(err)
	}
	defer r.Close()
	var raw map[string][]Entry
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		panic(err)
	}
	return buildIndex(raw)
})

func buildIndex(raw map[string][]Entry) index {
	out := index{providers: make(map[string]providerIndex, len(raw)), byModel: map[string][]Spec{}}
	for _, provider := range slices.Sorted(maps.Keys(raw)) {
		rows := raw[provider]
		p := providerIndex{map[string]Entry{}, map[string]Entry{}, map[string][]Entry{}, map[string][]Entry{}}
		for _, e := range rows {
			for _, id := range []string{e.ID, e.Alias} {
				if id != "" {
					p.exact[strings.ToLower(id)] = e
				}
			}
			for _, id := range []string{e.ID, e.Alias, e.Canonical} {
				if id == "" {
					continue
				}
				normalized := spellingKey(NormalizeID(id))
				old, ok := p.normalized[normalized]
				if !ok || newer(e, old) {
					p.normalized[normalized] = e
				}
			}
			if e.Family != "" && e.Thinks && len(e.Option("effort").Values) > 0 {
				p.families[e.Family] = append(p.families[e.Family], e)
			}
			if shape := versionless(NormalizeID(e.ID)); shape != "" && e.Thinks {
				p.kin[shape] = append(p.kin[shape], e)
			}
		}
		out.providers[provider] = p
		for key, entry := range p.normalized {
			// Every provider gets one vote per ID, regardless of aliases.
			out.byModel[key] = append(out.byModel[key], p.spec(provider, entry))
		}
	}
	return out
}

func newer(a, b Entry) bool {
	return a.ReleaseDate > b.ReleaseDate || a.ReleaseDate == b.ReleaseDate && a.ID > b.ID
}

var (
	tags           = regexp.MustCompile(`\s*(?:\[[^\]]*\]|\([^)]*\)|（[^）]*）|【[^】]*】|「[^」]*」)$`)
	bedrockVersion = regexp.MustCompile(`-v\d+:\d+$`)
	snapshotDate   = regexp.MustCompile(`-(?:20\d{2}-?\d{2}-?\d{2}|\d{6})$`)
	effortSuffix   = regexp.MustCompile(`-(?:minimal|low|medium|high|xhigh|max|thinking|fast)$`)
	glmVersion     = regexp.MustCompile(`^(glm-\d+)[p-](\d+)(-|$)`)
	kimiVersion    = regexp.MustCompile(`^(kimi-k\d+)p(\d+)(-|$)`)
	versionPart    = regexp.MustCompile(`^v?\d+(?:\.\d+)*$`)
)

func NormalizeID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	id = id[strings.LastIndex(id, "/")+1:]
	for _, geo := range []string{"global.", "us.", "us-gov.", "eu.", "apac.", "jp.", "au.", "ca.", "in."} {
		if rest, ok := strings.CutPrefix(id, geo); ok {
			id = rest
			break
		}
	}
	for _, maker := range []string{"anthropic.", "openai.", "google.", "deepseek.", "meta.", "mistral.", "amazon.", "qwen.", "moonshot.", "minimax.", "zai."} {
		id = strings.TrimPrefix(id, maker)
	}
	for {
		prior := id
		id = strings.TrimSpace(tags.ReplaceAllString(id, ""))
		id = strings.TrimSuffix(strings.TrimSuffix(id, ":free"), ":exacto")
		id = bedrockVersion.ReplaceAllString(id, "")
		id = snapshotDate.ReplaceAllString(id, "")
		id = effortSuffix.ReplaceAllString(id, "")
		id, _, _ = strings.Cut(id, "@")
		if id == prior {
			break
		}
	}
	id = glmVersion.ReplaceAllString(id, "$1.$2$3")
	return kimiVersion.ReplaceAllString(id, "$1.$2$3")
}

func spellingKey(id string) string { return strings.ReplaceAll(id, ".", "-") }

func versionless(id string) string {
	parts := strings.Split(id, "-")
	versioned, named := false, false
	for i, part := range parts {
		if versionPart.MatchString(part) {
			parts[i], versioned = "#", true
		} else {
			named = true
		}
	}
	if !versioned || !named {
		return ""
	}
	return strings.Join(parts, "-")
}

var makers = []string{"anthropic", "openai", "google", "deepseek", "xai", "moonshotai", "zhipuai", "zai", "minimax", "stepfun", "xiaomi", "alibaba", "alibaba-cn", "volcengine", "mistral", "longcat"}

func (p providerIndex) spec(provider string, entry Entry) Spec {
	if entry.Thinks && len(entry.Options) == 0 {
		var latest Entry
		for _, kin := range p.families[entry.Family] {
			if (entry.ReleaseDate == "" || kin.ReleaseDate <= entry.ReleaseDate) && newer(kin, latest) {
				latest = kin
			}
		}
		if effort := latest.Option("effort"); effort.Type != "" {
			entry.Options = []ReasoningOption{effort}
		}
	}
	verified := provider == "deepseek" || provider == "kimi-code-plan-cn" || provider == "kimi-code-plan-global"
	return Spec{Entry: entry, Provider: provider, ToggleOff: verified && entry.Option("toggle").Type != ""}
}

func lookup(p providerIndex, provider, id, bare string) (Spec, bool) {
	if e, ok := p.exact[id]; ok {
		return p.spec(provider, e), true
	}
	if e, ok := p.normalized[spellingKey(bare)]; ok {
		return p.spec(provider, e), true
	}
	return Spec{}, false
}

// ResolveModelSpec checks the provider, the original maker, catalog consensus,
// and the latest equivalent model in the family. The caller handles protocol fallbacks.
func ResolveModelSpec(catalogIDs []string, modelID string) Spec {
	all := bundled()
	id, bare := strings.ToLower(strings.TrimSpace(modelID)), NormalizeID(modelID)
	for _, pid := range catalogIDs {
		if spec, ok := lookup(all.providers[pid], pid, id, bare); ok {
			return spec
		}
	}
	if bare == "" || bare == "auto" || bare == "default" || bare == "free" {
		return Spec{}
	}
	for _, pid := range makers {
		if spec, ok := lookup(all.providers[pid], pid, id, bare); ok {
			return spec
		}
	}
	if votes := all.byModel[spellingKey(bare)]; len(votes) > 0 {
		return consensus(votes)
	}
	shape := versionless(bare)
	if shape == "" {
		return Spec{}
	}
	var best Spec
	for _, pid := range makers {
		p := all.providers[pid]
		for _, e := range p.kin[shape] {
			if n := p.spec(pid, e); len(n.Options) > 0 &&
				(best.ID == "" || e.ReleaseDate > best.ReleaseDate || pid == best.Provider && newer(e, best.Entry)) {
				best = n
				best.Inherited = true
			}
		}
	}
	return best
}

func consensus(votes []Spec) Spec {
	type tally struct {
		count int
		spec  Spec
	}
	byOptions := map[string]tally{}
	for _, spec := range votes {
		key := strings.Join(spec.Option("effort").Values, ",")
		if key == "" {
			switch {
			case spec.Option("toggle").Type != "":
				key = "toggle"
			case spec.Option("budget_tokens").Type != "":
				key = "budget"
			case spec.Thinks:
				key = "always"
			default:
				key = "none"
			}
		}
		record := byOptions[key]
		record.count++
		if record.spec.ID == "" || spec.Context > record.spec.Context {
			record.spec = spec
		}
		byOptions[key] = record
	}
	var best tally
	for _, key := range slices.Sorted(maps.Keys(byOptions)) {
		if record := byOptions[key]; record.count > best.count {
			best = record
		}
	}
	return best.spec
}
