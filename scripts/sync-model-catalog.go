//go:build ignore

// Command sync-model-catalog generates the embedded model capability snapshot.
package main

import (
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type option struct {
	Type   string   `json:"t"`
	Values []string `json:"v,omitempty"`
	Min    *int     `json:"min,omitempty"`
	Max    *int     `json:"max,omitempty"`
}

type entry struct {
	ID          string          `json:"id"`
	Alias       string          `json:"a,omitempty"`
	Family      string          `json:"f,omitempty"`
	Date        string          `json:"d,omitempty"`
	Canonical   string          `json:"c,omitempty"`
	Thinking    bool            `json:"r,omitempty"`
	Options     []option        `json:"o,omitempty"`
	Temperature *bool           `json:"t,omitempty"`
	Interleaved json.RawMessage `json:"i,omitempty"`
	Context     int             `json:"ctx,omitempty"`
	Input       int             `json:"in,omitempty"`
	Output      int             `json:"out,omitempty"`
}

type model struct {
	ID          string          `json:"id"`
	Family      string          `json:"family"`
	Date        string          `json:"release_date"`
	Canonical   string          `json:"canonical_model_id"`
	Thinking    bool            `json:"reasoning"`
	Temperature *bool           `json:"temperature"`
	Interleaved json.RawMessage `json:"interleaved"`
	Options     []struct {
		Type   string   `json:"type"`
		Values []string `json:"values"`
		Min    *int     `json:"min"`
		Max    *int     `json:"max"`
	} `json:"reasoning_options"`
	Limit struct{ Context, Input, Output int } `json:"limit"`
}

func main() {
	source := flag.String("source", "https://models.dev/api.json", "local models.dev JSON or .gz file, or URL")
	output := flag.String("output", "internal/services/llm/catalog/bundled/catalog.json.gz", "output gzip file")
	flag.Parse()
	if err := syncCatalog(*source, *output); err != nil {
		log.Fatal(err)
	}
}

func openSource(source string) (io.ReadCloser, error) {
	if !strings.HasPrefix(source, "https://") && !strings.HasPrefix(source, "http://") {
		return os.Open(source)
	}
	client := http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(source)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("fetch catalog: %s", resp.Status)
	}
	return resp.Body, nil
}

func syncCatalog(source, output string) error {
	input, err := openSource(source)
	if err != nil {
		return err
	}
	defer input.Close()
	var r io.Reader = input
	if strings.HasSuffix(source, ".gz") {
		gz, err := gzip.NewReader(input)
		if err != nil {
			return err
		}
		defer gz.Close()
		r = gz
	}
	var raw map[string]struct {
		Models map[string]model `json:"models"`
	}
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return err
	}
	result := make(map[string][]entry, len(raw))
	for pid, p := range raw {
		rows := make([]entry, 0, len(p.Models))
		for _, id := range slices.Sorted(maps.Keys(p.Models)) {
			m := p.Models[id]
			e := entry{ID: m.ID, Family: m.Family, Date: m.Date, Canonical: m.Canonical, Thinking: m.Thinking, Temperature: m.Temperature, Context: m.Limit.Context, Input: m.Limit.Input, Output: m.Limit.Output}
			if e.ID == "" {
				e.ID = id
			} else if e.ID != id {
				e.Alias = id
			}
			e.Interleaved = m.Interleaved
			for _, o := range m.Options {
				e.Options = append(e.Options, option{Type: o.Type, Values: o.Values, Min: o.Min, Max: o.Max})
			}
			rows = append(rows, e)
		}
		result[pid] = rows
	}
	if len(result) == 0 {
		return fmt.Errorf("empty model catalog")
	}
	if err := os.MkdirAll(filepath.Dir(output), 0755); err != nil {
		return err
	}
	dest, err := os.CreateTemp(filepath.Dir(output), ".catalog-*.gz")
	if err != nil {
		return err
	}
	defer os.Remove(dest.Name())
	defer dest.Close()
	gz, err := gzip.NewWriterLevel(dest, gzip.BestCompression)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(gz).Encode(result); err != nil {
		gz.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if err := dest.Close(); err != nil {
		return err
	}
	return os.Rename(dest.Name(), output)
}
