// Package clicmd implements the direct, scriptable SlimeBot commands.
package clicmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"slimebot/internal/apperrors"
	"slimebot/internal/command"
	"slimebot/internal/config"
	"slimebot/internal/configstore"
	"slimebot/internal/runtime"
)

// UsageError identifies invalid input separately from execution failures.
type UsageError = command.UsageError

func invalid(format string, args ...any) error { return UsageError{Err: fmt.Errorf(format, args...)} }

type Options struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Resume         func(string, string) error
	connect        func(context.Context, string) (runtime.LocalHostState, func(), error)
}

type invocation struct {
	Options
	ctx           context.Context
	cfg           config.Config
	store         *configstore.Store
	group, action string
	args, tail    []string
	flags         map[string][]string
}

type route struct {
	usage    string
	min, max int
	handle   func(*invocation) error
}

// The usage strings also declare accepted flags. A value flag is followed by <...>.
var routes = map[string]route{
	"run":               {"[prompt] [--model <id>] [--effort <level>] [--cwd <dir>] [--approval <auto|ask|read-only>] [--sandbox <read-only|workspace-write|danger-full-access>] [--session <id>] [--continue] [--format <text|json|jsonl>]", 0, 1, (*invocation).run},
	"config path":       {"", 0, 0, (*invocation).configuration},
	"config get":        {"<key>", 1, 1, (*invocation).configuration},
	"config set":        {"<key> <value>", 2, 2, (*invocation).configuration},
	"config unset":      {"<key>", 1, 1, (*invocation).configuration},
	"config edit":       {"", 0, 0, (*invocation).configuration},
	"config validate":   {"", 0, 0, (*invocation).configuration},
	"provider list":     {"", 0, 0, (*invocation).providers},
	"provider presets":  {"[--search <query>]", 0, 0, (*invocation).providers},
	"provider add":      {"<preset-or-id> --api-key <key> [--base-url <url>] [--protocol <protocol>] [--name <name>]", 1, 1, (*invocation).providers},
	"provider remove":   {"<id>", 1, 1, (*invocation).providers},
	"provider discover": {"<id> [--add]", 1, 1, (*invocation).providers},
	"model list":        {"[--provider <id>]", 0, 0, (*invocation).models},
	"model use":         {"<key> [--scope <default|platform|schedule>]", 1, 1, (*invocation).models},
	"model add":         {"<provider-id> <model-id> [--name <name>] [--context <tokens>]", 2, 2, (*invocation).models},
	"model remove":      {"<key>", 1, 1, (*invocation).models},
	"mcp list":          {"", 0, 0, (*invocation).servers},
	"mcp get":           {"<name>", 1, 1, (*invocation).servers},
	"mcp add":           {"<name> [--env <K=V>] [--transport <http|sse> <url> --header <K=V>] | <name> -- <command> [args...]", 1, 2, (*invocation).servers},
	"mcp enable":        {"<name>", 1, 1, (*invocation).servers},
	"mcp disable":       {"<name>", 1, 1, (*invocation).servers},
	"mcp remove":        {"<name>", 1, 1, (*invocation).servers},
	"mcp tools":         {"<name>", 1, 1, (*invocation).servers},
	"doctor":            {"", 0, 0, (*invocation).doctor},
	"session list":      {"[--limit <count>] [--project <dir>]", 0, 0, (*invocation).sessions},
	"session search":    {"<query>", 1, 1, (*invocation).sessions},
	"session export":    {"<id> [--format <md|json>] [-o <file>]", 1, 1, (*invocation).sessions},
	"session delete":    {"<id>", 1, 1, (*invocation).sessions},
	"skill list":        {"", 0, 0, (*invocation).skills},
	"skill enable":      {"<id>", 1, 1, (*invocation).skills},
	"skill disable":     {"<id>", 1, 1, (*invocation).skills},
	"skill remove":      {"<id>", 1, 1, (*invocation).skills},
	"instructions show": {"", 0, 0, (*invocation).instructions},
	"instructions set":  {"[text]", 0, 1, (*invocation).instructions},
	"instructions edit": {"", 0, 0, (*invocation).instructions},
	"usage":             {"[--period <today|7d|30d|all>] [--by <model|project|session>]", 0, 0, (*invocation).usage},
	"privacy status":    {"", 0, 0, (*invocation).privacy},
	"privacy on":        {"", 0, 0, (*invocation).privacy},
	"privacy off":       {"", 0, 0, (*invocation).privacy},
	"privacy mode":      {"<smart|rules|strict>", 1, 1, (*invocation).privacy},
	"privacy preview":   {"<text>", 1, 1, (*invocation).privacy},
}

func (c *invocation) flag(name string) string {
	if values := c.flags[name]; len(values) > 0 {
		return values[0]
	}
	return ""
}

func (c *invocation) has(name string) bool { return c.flags[name] != nil }

func (c *invocation) positive(name string, fallback int) (int, error) {
	if !c.has(name) {
		return fallback, nil
	}
	n, err := strconv.Atoi(c.flag(name))
	if err != nil || n <= 0 {
		return 0, invalid("%s must be a positive integer", name)
	}
	return n, nil
}

func (c *invocation) parse(args []string, r route) error {
	flags := map[string]bool{"--json": false, "--reveal": false}
	parts := strings.Fields(strings.NewReplacer("[", "", "]", "").Replace(r.usage))
	for i, name := range parts {
		if strings.HasPrefix(name, "-") && name != "--" {
			flags[name] = i+1 < len(parts) && strings.HasPrefix(parts[i+1], "<")
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if c.group == "mcp" && c.action == "add" {
				c.tail = args[i+1:]
			} else {
				c.args = append(c.args, args[i+1:]...)
			}
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" || (len(a) > 1 && a[1] >= '0' && a[1] <= '9') {
			c.args = append(c.args, a)
			continue
		}
		k, v, inline := strings.Cut(a, "=")
		value, ok := flags[k]
		if !ok {
			return invalid("unknown option %s", k)
		}
		if !value && inline {
			return invalid("%s does not take a value", k)
		}
		if value && !inline {
			i++
			if i >= len(args) || strings.HasPrefix(args[i], "--") {
				return invalid("missing value for %s", k)
			}
			v = args[i]
		}
		if value && strings.TrimSpace(v) == "" {
			return invalid("empty value for %s", k)
		}
		if c.has(k) && k != "--env" && k != "--header" {
			return invalid("duplicate option %s", k)
		}
		c.flags[k] = append(c.flags[k], v)
	}
	if len(c.args) < r.min || len(c.args) > r.max {
		return invalid("usage: slimebot %s %s %s", c.group, c.action, r.usage)
	}
	for i, s := range c.args {
		if strings.TrimSpace(s) == "" && !(c.action == "set" && i == r.max-1) {
			return invalid("empty argument")
		}
	}
	return nil
}

func help(out io.Writer, group string) error {
	var lines []string
	for name, r := range routes {
		if strings.Fields(name)[0] == group {
			lines = append(lines, strings.TrimSpace("  slimebot "+name+" "+r.usage))
		}
	}
	if len(lines) == 0 {
		return invalid("unknown command %q", group)
	}
	slices.Sort(lines)
	_, err := fmt.Fprintf(out, "Usage:\n  %s\n\nOptions: --json (machine-readable output), --reveal (show credentials)\n", strings.Join(lines, "\n  "))
	return err
}

func Execute(ctx context.Context, args []string, opts Options) error {
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	if opts.connect == nil {
		opts.connect = runtime.ConnectLocalHost
	}
	if len(args) == 0 {
		return invalid("missing command")
	}
	name, rest := args[0], args[1:]
	switch name {
	case "-p", "--print":
		name = "run"
	case "--resume", "--continue":
		if len(rest) == 1 && (rest[0] == "--help" || rest[0] == "-h") {
			_, err := fmt.Fprintln(opts.Stdout, "Usage: slimebot --resume [id] | --continue")
			return err
		}
		if len(rest) > 1 || name == "--continue" && len(rest) > 0 {
			return invalid("usage: slimebot --resume [id] | --continue")
		}
		if opts.Resume == nil {
			return errors.New("CLI unavailable")
		}
		return resume(ctx, name, rest, opts)
	}
	c := &invocation{Options: opts, ctx: ctx, group: name, flags: make(map[string][]string)}
	for _, s := range rest {
		if s == "--" {
			break
		}
		if s == "--help" || s == "-h" {
			return help(c.Stdout, name)
		}
	}
	if _, ok := routes[name]; !ok {
		if len(rest) == 0 {
			return invalid("missing subcommand for %s (see slimebot %s --help)", name, name)
		}
		c.action, rest = rest[0], rest[1:]
		name += " " + c.action
	}
	r, ok := routes[name]
	if !ok {
		return invalid("unknown command %q", name)
	}
	if err := c.parse(rest, r); err != nil {
		return err
	}
	if err := runtime.EnsureAndLoadEnv(); err != nil {
		return err
	}
	cfg, err := config.LoadValidated()
	if err != nil {
		return UsageError{Err: err}
	}
	c.cfg = cfg
	switch c.group {
	case "config", "provider", "model", "mcp", "privacy", "run":
		if name != "config path" && name != "config edit" && name != "provider presets" {
			if c.store, err = openStore(cfg); err != nil {
				return err
			}
		}
	}
	err = r.handle(c)
	if errors.Is(err, apperrors.ErrInvalidInput) || errors.Is(err, apperrors.ErrNotFound) {
		return UsageError{Err: err}
	}
	return err
}

func (c *invocation) output(data any) error {
	if !c.has("--json") {
		if s, ok := data.(string); ok {
			_, err := fmt.Fprintln(c.Stdout, s)
			return err
		}
	}
	enc := json.NewEncoder(c.Stdout)
	if !c.has("--json") {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(data)
}

func (c *invocation) done(err error) error {
	if err != nil {
		return err
	}
	if c.has("--json") {
		return c.output(map[string]bool{"ok": true})
	}
	_, err = fmt.Fprintln(c.Stderr, "OK")
	return err
}

func (c *invocation) input() (string, error) {
	if f, ok := c.Stdin.(*os.File); ok {
		info, err := f.Stat()
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeCharDevice != 0 {
			return "", nil
		}
	}
	return c.readInput(func() (string, error) {
		b, err := io.ReadAll(c.Stdin)
		return string(b), err
	})
}

// A pipe or an interactive approval may block on input after Ctrl+C.
func (c *invocation) readInput(read func() (string, error)) (string, error) {
	type input struct {
		text string
		err  error
	}
	done := make(chan input, 1)
	go func() { s, err := read(); done <- input{s, err} }()
	select {
	case <-c.ctx.Done():
		return "", c.ctx.Err()
	case v := <-done:
		return v.text, v.err
	}
}

func absolute(dir string) (string, error) { return filepath.Abs(runtime.ExpandHome(dir)) }
