// Package configstore persists the declarative configuration shared by SlimeBot entry points.
package configstore

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	"slimebot/internal/apperrors"

	"gorm.io/gorm"
)

//go:embed config.schema.json
var schema []byte

type object map[string]json.RawMessage

type document struct {
	Schema           string                   `json:"$schema"`
	Version          int                      `json:"version"`
	DefaultModel     string                   `json:"defaultModel"`
	ThinkingLevel    string                   `json:"thinkingLevel"`
	Providers        map[string]providerEntry `json:"providers"`
	Models           map[string]modelEntry    `json:"models"`
	MCPServers       map[string]object        `json:"mcpServers"`
	ACPAgents        map[string]acpEntry      `json:"acpAgents"`
	MessagePlatforms map[string]platformEntry `json:"messagePlatforms"`
	Settings         object                   `json:"settings"`
	envelope         object
}

func initMap[M ~map[string]V, V any](m *M) {
	if *m == nil {
		*m = make(M)
	}
}

func (d *document) init() {
	if d.Schema == "" {
		d.Schema = "./config.schema.json"
	}
	if d.Version == 0 {
		d.Version = 1
	}
	initMap(&d.Providers)
	initMap(&d.Models)
	initMap(&d.MCPServers)
	initMap(&d.ACPAgents)
	initMap(&d.MessagePlatforms)
	initMap(&d.Settings)
}

func decodeDocument(data []byte) (*document, error) {
	d := &document{}
	if err := json.Unmarshal(data, &d.envelope); err != nil {
		return nil, err
	}
	if d.envelope == nil {
		return nil, errors.New("expected a JSON object")
	}
	if err := json.Unmarshal(data, d); err != nil {
		return nil, err
	}
	d.init()
	return d, nil
}

func (d *document) encode() ([]byte, error) {
	for key, entry := range d.Providers {
		if entry.Name == key {
			entry.Name = ""
			d.Providers[key] = entry
		}
	}
	for key, entry := range d.Models {
		if entry.Name == fallback(entry.Model, key) {
			entry.Name = ""
			d.Models[key] = entry
		}
	}
	for key, fields := range d.MCPServers {
		delete(fields, "id")
		delete(fields, "createdAt")
		delete(fields, "updatedAt")
		var name string
		if json.Unmarshal(fields["name"], &name) == nil && name == key {
			delete(fields, "name")
		}
	}
	for key, entry := range d.ACPAgents {
		if entry.Name == key {
			entry.Name = ""
			d.ACPAgents[key] = entry
		}
	}
	for key, entry := range d.MessagePlatforms {
		initMap(&entry.Auth)
		d.MessagePlatforms[key] = entry
	}
	data, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	initMap(&d.envelope)
	if err := json.Unmarshal(data, &d.envelope); err != nil {
		return nil, err
	}
	data, err = json.MarshalIndent(d.envelope, "", "  ")
	return append(data, '\n'), err
}

type snapshot struct {
	doc  *document
	info os.FileInfo
}

type Store struct {
	path string
	mu   sync.Mutex
	last snapshot
}

// Open loads the JSON config, or creates it from a snapshot of the legacy database.
func Open(path string, legacyDB *gorm.DB) (*Store, error) {
	schemaPath := filepath.Join(filepath.Dir(path), "config.schema.json")
	if strings.EqualFold(filepath.Clean(path), schemaPath) {
		return nil, fmt.Errorf("configuration path %s is reserved for the JSON Schema", path)
	}
	s := &Store{path: path}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	current, _, err := s.load(false)
	if errors.Is(err, os.ErrNotExist) {
		d := &document{}
		d.init()
		remaps, migrateErr := migrate(d, legacyDB)
		if migrateErr != nil {
			return nil, fmt.Errorf("migrate SQLite configuration: %w", migrateErr)
		}
		saveErr := s.save(d, nil)
		if saveErr != nil && !errors.Is(saveErr, apperrors.ErrConflict) {
			return nil, saveErr
		}
		if saveErr == nil {
			if err := remaps.applySQLite(legacyDB); err != nil {
				return nil, fmt.Errorf("update migrated SQLite references: %w", err)
			}
		}
		current, _, err = s.load(false)
	}
	if err != nil {
		return nil, err
	}
	s.last = current
	existing, err := os.ReadFile(schemaPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if !bytes.Equal(existing, schema) {
		if err := atomicWrite(schemaPath, schema, nil); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) load(force bool) (snapshot, []byte, error) {
	file, err := os.Open(s.path)
	if err != nil {
		return snapshot{}, nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return snapshot{}, nil, err
	}
	last := s.last.info
	if !force && last != nil && info.Size() == last.Size() &&
		info.ModTime().Equal(last.ModTime()) && os.SameFile(info, last) {
		return s.last, nil, nil
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return snapshot{}, nil, err
	}
	d, err := decodeDocument(data)
	if err != nil {
		return snapshot{}, nil, fmt.Errorf("parse configuration %s: %w", s.path, err)
	}
	var previous map[string]acpEntry
	if s.last.doc != nil {
		previous = s.last.doc.ACPAgents
	}
	d.refreshACPRevisions(previous, info.ModTime())
	return snapshot{doc: d, info: info}, data, nil
}

func (s *Store) read(ctx context.Context, read func(*document) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	current, _, err := s.load(false)
	if err != nil {
		return err
	}
	s.last = current
	return read(current.doc)
}

func (s *Store) write(ctx context.Context, change func(*document) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	current, previous, err := s.load(true)
	if err != nil {
		return err
	}
	if err := change(current.doc); err != nil {
		return err
	}
	if err := s.save(current.doc, previous); err != nil {
		return err
	}
	// Keep ACP revisions, but stat and re-read the new file on the next access.
	s.last = snapshot{doc: current.doc}
	return nil
}

func (s *Store) save(d *document, previous []byte) error {
	data, err := d.encode()
	if err != nil {
		return err
	}
	return s.replace(data, previous)
}

func (s *Store) replace(data, previous []byte) error {
	return atomicWrite(s.path, data, func() error {
		current, err := os.ReadFile(s.path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if (previous == nil) != errors.Is(err, os.ErrNotExist) || !bytes.Equal(previous, current) {
			return fmt.Errorf("configuration %s changed during write: %w", s.path, apperrors.ErrConflict)
		}
		return nil
	})
}

func atomicWrite(path string, data []byte, beforeReplace func() error) error {
	// CreateTemp uses 0600 and keeps the temporary file on the same filesystem.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".slimebot-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if beforeReplace != nil {
		if err := beforeReplace(); err != nil {
			return err
		}
	}
	// os.Rename replaces the destination via MoveFileEx on Windows.
	return os.Rename(tmp.Name(), path)
}

func slugify(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range raw {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_':
			b.WriteRune(r)
			prevDash = false
		case r > 127 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
			prevDash = false
		default:
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-.")
}

func sanitizeKey(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/?#\`, r) {
			b.WriteByte('-')
			continue
		}
		b.WriteRune(r)
	}
	return strings.Trim(b.String(), "- ")
}

func uniqueKey[V any](m map[string]V, base string, reserved ...string) string {
	if _, exists := m[base]; !exists && !slices.Contains(reserved, base) {
		return base
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d", base, n)
		if _, exists := m[candidate]; !exists && !slices.Contains(reserved, candidate) {
			return candidate
		}
	}
}

func fallback[T comparable](value, defaultValue T) T {
	var zero T
	if value == zero {
		return defaultValue
	}
	return value
}

func enabled(value *bool) bool { return value == nil || *value }

func jsonValue(value any) json.RawMessage {
	// Callers pass only JSON-native values with no custom encoding errors.
	data, _ := json.Marshal(value)
	return data
}
