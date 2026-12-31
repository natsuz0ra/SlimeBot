package clicmd

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"

	"slimebot/internal/config"
	"slimebot/internal/configstore"
	"slimebot/internal/repositories"
	"slimebot/internal/runtime/agent"
)

// Preserve the first-start SQLite import even when the first command is offline.
func openStore(cfg config.Config) (*configstore.Store, error) {
	if _, err := os.Stat(cfg.ConfigPath); errors.Is(err, os.ErrNotExist) {
		if _, err = os.Stat(cfg.DBPath); err == nil {
			owner, err := agent.AcquireOwner(cfg.DBPath + ".runtime.lock")
			if err != nil {
				return nil, err
			}
			defer owner.Close()
			db, err := repositories.NewSQLite(cfg.DBPath)
			if err != nil {
				return nil, err
			}
			defer repositories.New(db).Close()
			return configstore.Open(cfg.ConfigPath, db)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	store, err := configstore.Open(cfg.ConfigPath, nil)
	if err != nil {
		if raw, readErr := os.ReadFile(cfg.ConfigPath); readErr == nil && configstore.Validate(raw) != nil {
			return nil, UsageError{Err: err}
		}
	}
	return store, err
}

const hidden = "[REDACTED]"

func sensitive(name string) bool {
	n := strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(name))
	switch n {
	case "auth", "authorization", "headers", "providerheaders", "env", "args", "cookie", "password", "credentials", "apikey", "secret", "token", "privatekey":
		return true
	}
	return strings.HasSuffix(n, "apikey") || strings.HasSuffix(n, "token") || strings.HasSuffix(n, "secret") || strings.HasSuffix(n, "password")
}

func safeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return hidden
	}
	if u.User == nil && u.RawQuery == "" && u.Fragment == "" {
		return raw
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func redact(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for key, item := range x {
			if sensitive(key) {
				x[key] = hidden
				continue
			}
			if key == "url" || key == "baseUrl" {
				if raw, ok := item.(string); ok {
					x[key] = safeURL(raw)
					continue
				}
			}
			x[key] = redact(item)
		}
	case []any:
		for i, item := range x {
			x[i] = redact(item)
		}
	}
	return v
}

func (c *invocation) edit(path string) error {
	editor := strings.Fields(cmp.Or(os.Getenv("VISUAL"), os.Getenv("EDITOR")))
	if len(editor) == 0 {
		return invalid("set VISUAL or EDITOR to edit files")
	}
	cmd := exec.CommandContext(c.ctx, editor[0], append(editor[1:], path)...)
	cmd.Stdin = c.Stdin
	cmd.Stdout = c.Stderr
	cmd.Stderr = c.Stderr
	return cmd.Run()
}

func (c *invocation) configuration() error {
	path := c.cfg.ConfigPath
	switch c.action {
	case "path":
		return c.output(path)
	case "edit":
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			if _, err = openStore(c.cfg); err != nil {
				return err
			}
		}
		return c.done(configstore.EditFile(c.ctx, path, c.edit))
	case "validate":
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err = configstore.Validate(b); err != nil {
			return UsageError{Err: err}
		}
		return c.done(nil)
	}
	key := c.args[0]
	parts := strings.Split(key, ".")
	if slices.Contains(parts, "") {
		return invalid("invalid key %q", key)
	}
	if c.action == "get" {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var root map[string]any
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		if err = d.Decode(&root); err != nil {
			return err
		}
		if !c.has("--reveal") {
			redact(root)
		}
		v, err := lookup(root, resolveParts(root, parts))
		if err != nil {
			return err
		}
		return c.output(v)
	}
	return c.done(c.store.EditJSON(c.ctx, func(root map[string]any) error {
		parts = resolveParts(root, parts)
		obj := root
		for i, k := range parts[:len(parts)-1] {
			if _, ok := obj[k]; !ok && c.action == "set" {
				obj[k] = map[string]any{}
			}
			var ok bool
			if obj, ok = obj[k].(map[string]any); !ok {
				return invalid("%s is not an object", strings.Join(parts[:i+1], "."))
			}
		}
		k := parts[len(parts)-1]
		if c.action == "unset" {
			if _, ok := obj[k]; !ok {
				return invalid("key not found: %s", key)
			}
			delete(obj, k)
			return nil
		}
		value, err := configstore.ParseValue(parts, c.args[1])
		if err != nil {
			return err
		}
		obj[k] = value
		return nil
	}))
}

// A catalog key can itself contain dots (e.g. magpie:anthropic/claude-4.5).
func resolveParts(root map[string]any, parts []string) []string {
	var result []string
	obj := root
	for len(parts) > 0 {
		i := len(parts)
		for ; i > 1; i-- {
			if _, ok := obj[strings.Join(parts[:i], ".")]; ok {
				break
			}
		}
		key := strings.Join(parts[:i], ".")
		result = append(result, key)
		obj, _ = obj[key].(map[string]any)
		parts = parts[i:]
	}
	return result
}

func lookup(root map[string]any, parts []string) (any, error) {
	var v any = root
	for _, key := range parts {
		if v == hidden {
			return hidden, nil
		}
		obj, ok := v.(map[string]any)
		if !ok {
			return nil, invalid("expected object before %s", key)
		}
		v, ok = obj[key]
		if !ok {
			return nil, invalid("key not found: %s", key)
		}
	}
	return v, nil
}
