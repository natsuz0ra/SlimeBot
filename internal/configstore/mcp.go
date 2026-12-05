package configstore

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"slimebot/internal/domain"
	"slimebot/internal/mcp"
)

type mcpMetadata struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
}

func mcpFromDomain(key string, item domain.MCPConfig) (object, error) {
	var fields object
	if err := json.Unmarshal([]byte(item.Config), &fields); err != nil {
		return nil, fmt.Errorf("parse MCP config %s: %w", item.ID, err)
	}
	initMap(&fields)
	delete(fields, "id")
	delete(fields, "name")
	if item.Name != "" && item.Name != key {
		fields["name"] = jsonValue(item.Name)
	}
	fields["enabled"] = jsonValue(item.IsEnabled)
	return fields, nil
}

func mcpToDomain(key string, fields object) (domain.MCPConfig, error) {
	var entry struct {
		mcpMetadata
		mcp.ServerConfig
	}
	if err := json.Unmarshal(jsonValue(fields), &entry); err != nil {
		return domain.MCPConfig{}, fmt.Errorf("parse MCP server %s: %w", key, err)
	}
	config := maps.Clone(fields)
	initMap(&config)
	for _, name := range []string{"id", "name", "enabled", "createdAt", "updatedAt"} {
		delete(config, name)
	}
	config["transport"] = jsonValue(entry.EffectiveTransport())
	return domain.MCPConfig{
		ID: fallback(entry.ID, key), Name: fallback(entry.Name, key), Config: string(jsonValue(config)),
		IsEnabled: enabled(entry.Enabled),
	}, nil
}

func (d *document) mcpKey(name string) string {
	return uniqueKey(d.MCPServers, fallback(sanitizeKey(name), "mcp"))
}

func (s *Store) ListMCPConfigs(ctx context.Context) ([]domain.MCPConfig, error) {
	return s.listMCP(ctx, false)
}

func (s *Store) ListEnabledMCPConfigs(ctx context.Context) ([]domain.MCPConfig, error) {
	return s.listMCP(ctx, true)
}

func (s *Store) listMCP(ctx context.Context, enabledOnly bool) ([]domain.MCPConfig, error) {
	items := make([]domain.MCPConfig, 0)
	err := s.read(ctx, func(d *document) error {
		for key, fields := range d.MCPServers {
			item, err := mcpToDomain(key, fields)
			if err != nil {
				return err
			}
			if !enabledOnly || item.IsEnabled {
				items = append(items, item)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(items, func(a, b domain.MCPConfig) int { return compareNamed(a.Name, a.ID, b.Name, b.ID) })
	return items, nil
}

func (s *Store) CreateMCPConfig(ctx context.Context, item domain.MCPConfig) (*domain.MCPConfig, error) {
	err := s.write(ctx, func(d *document) error {
		key := d.mcpKey(item.Name)
		item.ID = key
		fields, err := mcpFromDomain(key, item)
		if err == nil {
			d.MCPServers[key] = fields
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *Store) UpdateMCPConfig(ctx context.Context, id string, item domain.MCPConfig) error {
	return s.write(ctx, func(d *document) error {
		for key, fields := range d.MCPServers {
			current, err := mcpToDomain(key, fields)
			if err != nil {
				return err
			}
			if current.ID == id {
				item.ID = id
				next, err := mcpFromDomain(key, item)
				if err == nil {
					d.MCPServers[key] = next
				}
				return err
			}
		}
		return nil
	})
}

func (s *Store) DeleteMCPConfig(ctx context.Context, id string) error {
	return s.write(ctx, func(d *document) error {
		for key, fields := range d.MCPServers {
			item, err := mcpToDomain(key, fields)
			if err != nil {
				return err
			}
			if item.ID == id {
				delete(d.MCPServers, key)
				break
			}
		}
		return nil
	})
}
