package clicmd

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"slimebot/internal/domain"
	"slimebot/internal/mcp"
	service "slimebot/internal/services/config"
)

func pairs(entries []string) (map[string]string, error) {
	result := make(map[string]string)
	for _, entry := range entries {
		k, v, ok := strings.Cut(entry, "=")
		if !ok || strings.TrimSpace(k) == "" || strings.ContainsAny(entry, "\x00\r\n") {
			return nil, invalid("expected K=V")
		}
		result[k] = v
	}
	return result, nil
}

func validEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

func (c *invocation) addServer() error {
	fields := map[string]any{}
	env, err := pairs(c.flags["--env"])
	if err != nil {
		return err
	}
	if len(env) > 0 {
		fields["env"] = env
	}
	switch c.flag("--transport") {
	case "", "stdio":
		if len(c.args) != 1 || len(c.tail) == 0 || strings.TrimSpace(c.tail[0]) == "" || c.has("--header") {
			return invalid("usage: slimebot mcp add <name> -- <command> [args...]")
		}
		fields["transport"] = "stdio"
		fields["command"] = c.tail[0]
		fields["args"] = c.tail[1:]
	case "http", "streamable_http", "sse":
		if len(c.args) != 2 || !validEndpoint(c.args[1]) || len(c.tail) > 0 {
			return invalid("remote MCP requires an HTTP(S) URL")
		}
		headers, err := pairs(c.flags["--header"])
		if err != nil {
			return err
		}
		fields["transport"] = "streamable_http"
		if c.flag("--transport") == "sse" {
			fields["transport"] = "sse"
		}
		fields["url"] = c.args[1]
		fields["headers"] = headers
	default:
		return invalid("invalid MCP transport")
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	svc := service.NewMCPConfigService(c.store, nil)
	_, err = svc.Create(c.ctx, service.MCPConfigInput{Name: c.args[0], Config: string(raw), IsEnabled: true})
	return c.done(err)
}

func (c *invocation) servers() error {
	items, err := c.store.ListMCPConfigs(c.ctx)
	if err != nil {
		return err
	}
	views := make([]map[string]any, 0, len(items))
	var found *domain.MCPConfig
	for _, item := range items {
		if len(c.args) > 0 && item.ID != c.args[0] && item.Name != c.args[0] {
			continue
		}
		if len(c.args) > 0 && found != nil {
			return invalid("ambiguous MCP name")
		}
		found = &item
		var view map[string]any
		if err = json.Unmarshal([]byte(item.Config), &view); err != nil {
			return err
		}
		view["id"], view["name"], view["enabled"] = item.ID, item.Name, item.IsEnabled
		if !c.has("--reveal") {
			redact(view)
		}
		views = append(views, view)
	}
	if c.action == "list" {
		return c.output(views)
	}
	if c.action == "add" {
		if found != nil {
			return invalid("MCP server already exists")
		}
		return c.addServer()
	}
	if found == nil {
		return invalid("MCP server not found")
	}
	switch c.action {
	case "get":
		return c.output(views[0])
	case "tools":
		manager := mcp.NewManager()
		defer manager.CloseAll()
		result, err := service.NewMCPConfigService(c.store, manager).GetTools(c.ctx, found.ID)
		if err != nil {
			return err
		}
		if result.Status == service.MCPToolStatusError {
			if c.has("--reveal") {
				return errors.New(result.Error)
			}
			return errors.New("MCP tools unavailable (use --reveal for server error details)")
		}
		return c.output(result)
	case "remove":
		return c.done(c.store.DeleteMCPConfig(c.ctx, found.ID))
	default:
		found.IsEnabled = c.action == "enable"
		return c.done(c.store.UpdateMCPConfig(c.ctx, found.ID, *found))
	}
}
