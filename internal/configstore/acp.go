package configstore

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
)

type acpEntry struct {
	Name       string            `json:"name,omitempty"`
	Command    string            `json:"command,omitempty"`
	Args       []string          `json:"args,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	DefaultCwd string            `json:"defaultCwd,omitempty"`
	TimeoutSec int               `json:"timeoutSec,omitempty"`
	Enabled    *bool             `json:"enabled,omitempty"`
	revision   time.Time
}

func acpFromDomain(item domain.ACPConfig) (acpEntry, error) {
	entry := acpEntry{
		Name: item.Name, Command: item.Command, DefaultCwd: item.DefaultCwd,
		TimeoutSec: item.TimeoutSec, Enabled: &item.IsEnabled, revision: item.UpdatedAt,
	}
	if item.ArgsJSON != "" {
		if err := json.Unmarshal([]byte(item.ArgsJSON), &entry.Args); err != nil {
			return acpEntry{}, fmt.Errorf("parse ACP agent %s args: %w", item.ID, err)
		}
	}
	if item.EnvJSON != "" {
		if err := json.Unmarshal([]byte(item.EnvJSON), &entry.Env); err != nil {
			return acpEntry{}, fmt.Errorf("parse ACP agent %s env: %w", item.ID, err)
		}
	}
	return entry, nil
}

func (a acpEntry) value(id string) domain.ACPConfig {
	args := a.Args
	if args == nil {
		args = []string{}
	}
	env := a.Env
	initMap(&env)
	return domain.ACPConfig{
		ID: id, Name: fallback(a.Name, id), Command: a.Command, DefaultCwd: a.DefaultCwd,
		ArgsJSON: string(jsonValue(args)), EnvJSON: string(jsonValue(env)),
		TimeoutSec: fallback(a.TimeoutSec, 300), IsEnabled: enabled(a.Enabled),
		UpdatedAt: a.revision,
	}
}

func (d *document) refreshACPRevisions(previous map[string]acpEntry, modified time.Time) {
	for id, entry := range d.ACPAgents {
		old, exists := previous[id]
		entry.revision = modified
		if exists {
			// An external edit changes the in-memory revision used for optimistic locking.
			if entry.sameConfig(old) {
				entry.revision = old.revision
			} else if !entry.revision.After(old.revision) {
				entry.revision = nextRevision(old.revision)
			}
		}
		d.ACPAgents[id] = entry
	}
}

func (a acpEntry) sameConfig(b acpEntry) bool {
	return a.Name == b.Name && a.Command == b.Command && a.DefaultCwd == b.DefaultCwd &&
		a.TimeoutSec == b.TimeoutSec && enabled(a.Enabled) == enabled(b.Enabled) &&
		slices.Equal(a.Args, b.Args) && maps.Equal(a.Env, b.Env)
}

func nextRevision(old time.Time) time.Time {
	now := time.Now().UTC()
	if !now.After(old) {
		return old.Add(time.Nanosecond)
	}
	return now
}

func (s *Store) ListACPConfigs(ctx context.Context) ([]domain.ACPConfig, error) {
	items := make([]domain.ACPConfig, 0)
	err := s.read(ctx, func(d *document) error {
		for id, entry := range d.ACPAgents {
			items = append(items, entry.value(id))
		}
		return nil
	})
	slices.SortFunc(items, func(a, b domain.ACPConfig) int { return compareNamed(a.Name, a.ID, b.Name, b.ID) })
	return items, err
}

func (s *Store) GetACPConfig(ctx context.Context, id string) (domain.ACPConfig, error) {
	var value domain.ACPConfig
	err := s.read(ctx, func(d *document) error {
		if entry, ok := d.ACPAgents[id]; ok {
			value = entry.value(id)
			return nil
		}
		return apperrors.ErrNotFound
	})
	return value, err
}

func (d *document) acpKey(name, command string) string {
	base := slugify(name)
	if base == "" {
		base = slugify(filepath.Base(command))
	}
	if base == "" {
		base = "agent"
	}
	return uniqueKey(d.ACPAgents, base)
}

func (s *Store) CreateACPConfig(ctx context.Context, value *domain.ACPConfig) error {
	item := *value
	item.UpdatedAt = time.Now().UTC()
	entry, err := acpFromDomain(item)
	if err != nil {
		return err
	}
	if err := s.write(ctx, func(d *document) error {
		if item.ID == "" {
			item.ID = d.acpKey(item.Name, item.Command)
		} else if _, exists := d.ACPAgents[item.ID]; exists {
			return apperrors.ErrConflict
		}
		d.ACPAgents[item.ID] = entry
		return nil
	}); err != nil {
		return err
	}
	*value = item
	return nil
}

func (s *Store) UpdateACPConfig(ctx context.Context, value *domain.ACPConfig) error {
	var updated time.Time
	err := s.write(ctx, func(d *document) error {
		current, exists := d.ACPAgents[value.ID]
		if !exists || !current.revision.Equal(value.UpdatedAt) {
			return fmt.Errorf("ACP configuration changed: %w", apperrors.ErrInvalidInput)
		}
		item := *value
		updated = nextRevision(current.revision)
		item.UpdatedAt = updated
		entry, err := acpFromDomain(item)
		if err == nil {
			d.ACPAgents[value.ID] = entry
		}
		return err
	})
	if err == nil {
		value.UpdatedAt = updated
	}
	return err
}

func (s *Store) DeleteACPConfig(ctx context.Context, id string) error {
	return s.write(ctx, func(d *document) error {
		if _, exists := d.ACPAgents[id]; !exists {
			return apperrors.ErrNotFound
		}
		delete(d.ACPAgents, id)
		return nil
	})
}
