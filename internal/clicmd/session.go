package clicmd

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"slimebot/internal/config"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/runtime"
	"slimebot/internal/services/session"
)

type host struct {
	state runtime.LocalHostState
	cwd   string
}

func (c *invocation) host(cwd string) (*host, func(), error) {
	db, err := filepath.Abs(c.cfg.DBPath)
	if err != nil {
		return nil, nil, err
	}
	state, release, err := c.connect(c.ctx, db)
	if err != nil {
		return nil, nil, err
	}
	return &host{state, cwd}, release, nil
}

func (h *host) headers() http.Header {
	headers := http.Header{}
	headers.Set("X-CLI-Token", h.state.Token)
	headers.Set("X-CLI-Working-Directory", url.PathEscape(h.cwd))
	headers.Set("Content-Type", "application/json")
	return headers
}

func (h *host) request(ctx context.Context, method, path string, body, target any) error {
	var input bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&input).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+h.state.Address+"/api/sessions"+path, &input)
	if err != nil {
		return err
	}
	req.Header = h.headers()
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		if resp.StatusCode == 400 || resp.StatusCode == 404 {
			return invalid("session request rejected: %s", resp.Status)
		}
		return fmt.Errorf("session request failed: %s", resp.Status)
	}
	if target == nil {
		return nil
	}
	if writer, ok := target.(io.Writer); ok {
		_, err = io.Copy(writer, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(target)
}

func (h *host) list(ctx context.Context, limit int, project string, latest bool) ([]domain.Session, error) {
	items := []domain.Session{}
	for offset := 0; ; {
		var page struct {
			Sessions []domain.Session
			HasMore  bool
		}
		if err := h.request(ctx, "GET", fmt.Sprintf("?limit=200&offset=%d", offset), nil, &page); err != nil {
			return nil, err
		}
		for _, s := range page.Sessions {
			if constants.IsMessagePlatformSessionID(s.ID) || project != "" && filepath.Clean(s.WorkingDirectory) != project {
				continue
			}
			if latest {
				if len(items) == 0 || s.UpdatedAt.After(items[0].UpdatedAt) {
					items = []domain.Session{s}
				}
				// Pinned chats sort first. Remaining unpinned chats are already newest first.
				if !s.IsPinned {
					return items, nil
				}
			} else {
				items = append(items, s)
				if len(items) >= limit {
					return items, nil
				}
			}
		}
		if !page.HasMore || len(page.Sessions) == 0 {
			return items, nil
		}
		offset += len(page.Sessions)
	}
}

func sessionPath(id string) (string, error) {
	if id == "." || id == ".." || strings.ContainsAny(id, "/\\") || constants.IsMessagePlatformSessionID(id) {
		return "", invalid("invalid session ID")
	}
	return "/" + url.PathEscape(id), nil
}

func (c *invocation) sessions() error {
	limit, err := c.positive("--limit", 50)
	if err != nil {
		return err
	}
	project := c.flag("--project")
	if project != "" {
		project, err = absolute(project)
		if err != nil {
			return err
		}
		if resolved, e := filepath.EvalSymlinks(project); e == nil {
			project = resolved
		}
	}
	format := cmp.Or(c.flag("--format"), "md")
	if format != "md" && format != "json" {
		return invalid("expected --format md or json")
	}
	var path string
	if c.action == "delete" || c.action == "export" {
		path, err = sessionPath(c.args[0])
		if err != nil {
			return err
		}
	}
	h, release, err := c.host(project)
	if err != nil {
		return err
	}
	defer release()
	switch c.action {
	case "list":
		items, err := h.list(c.ctx, limit, project, false)
		if err != nil {
			return err
		}
		return c.output(items)
	case "search":
		var result session.SearchResult
		if err = h.request(c.ctx, "GET", "/search?q="+url.QueryEscape(c.args[0]), nil, &result); err != nil {
			return err
		}
		return c.output(result.Hits)
	case "delete":
		return c.done(h.request(c.ctx, "DELETE", path, nil, nil))
	}
	out := c.flag("-o")
	if c.has("--json") && out == "" {
		format = "json"
	}
	if format == "md" {
		format = "markdown"
	}
	var data bytes.Buffer
	if err = h.request(c.ctx, "GET", path+"/export?format="+format+"&includeTools="+fmt.Sprint(c.has("--reveal")), nil, &data); err != nil {
		return err
	}
	if out == "" {
		_, err = io.Copy(c.Stdout, &data)
		return err
	}
	return c.done(os.WriteFile(runtime.ExpandHome(out), data.Bytes(), 0600))
}

func (c *invocation) selectSession(h *host) (domain.Session, error) {
	var s domain.Session
	if c.has("--continue") {
		items, err := h.list(c.ctx, 1, h.cwd, true)
		if err != nil {
			return s, err
		}
		if len(items) == 0 {
			return s, invalid("no session in %s", h.cwd)
		}
		return items[0], nil
	}
	if id := c.flag("--session"); id != "" {
		path, err := sessionPath(id)
		if err != nil {
			return s, err
		}
		if err = h.request(c.ctx, "GET", path, nil, &s); err != nil {
			return s, err
		}
		if s.ID != id {
			return s, errors.New("session ID mismatch")
		}
		if s.WorkingDirectory != "" {
			if c.has("--cwd") && filepath.Clean(s.WorkingDirectory) != h.cwd {
				return s, invalid("session belongs to a different directory")
			}
			h.cwd = s.WorkingDirectory
		}
		return s, nil
	}
	err := h.request(c.ctx, "POST", "", map[string]string{"workingDirectory": h.cwd}, &s)
	return s, err
}

func resume(ctx context.Context, name string, args []string, opts Options) error {
	if err := runtime.EnsureAndLoadEnv(); err != nil {
		return err
	}
	if name == "--resume" && len(args) == 0 {
		return opts.Resume("", "")
	}
	cfg, err := config.LoadValidated()
	if err != nil {
		return UsageError{Err: err}
	}
	c := &invocation{ctx: ctx, Options: opts, cfg: cfg, flags: map[string][]string{}}
	if name == "--continue" {
		c.flags["--continue"] = []string{""}
	} else {
		if args[0] == "" || strings.HasPrefix(args[0], "-") {
			return invalid("expected session ID")
		}
		c.flags["--session"] = args
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	cwd, err = session.ValidateWorkingDirectory(cwd)
	if err != nil {
		return err
	}
	h, release, err := c.host(cwd)
	if err != nil {
		return err
	}
	s, err := c.selectSession(h)
	release()
	if err != nil {
		return err
	}
	return opts.Resume(s.ID, s.Name)
}
