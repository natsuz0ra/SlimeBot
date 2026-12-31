package clicmd

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/services/llm"
	"slimebot/internal/services/session"

	"github.com/gorilla/websocket"
)

func (c *invocation) run() error {
	format, approval, mode := cmp.Or(c.flag("--format"), "text"), c.flag("--approval"), c.flag("--sandbox")
	if c.has("--json") {
		if c.has("--format") && format != "json" {
			return invalid("--json conflicts with --format")
		}
		format = "json"
	}
	if !slices.Contains([]string{"text", "json", "jsonl"}, format) {
		return invalid("invalid format")
	}
	if !slices.Contains([]string{"", "auto", "ask", "read-only"}, approval) {
		return invalid("invalid approval mode")
	}
	if !slices.Contains([]string{"", "workspace-write", "danger-full-access", "read-only"}, mode) {
		return invalid("invalid sandbox mode")
	}
	if approval == "read-only" && mode != "" && mode != "read-only" {
		return invalid("read-only approval conflicts with sandbox mode")
	}
	if c.has("--session") && c.has("--continue") {
		return invalid("--session and --continue are mutually exclusive")
	}
	if c.has("--session") {
		if _, err := sessionPath(c.flag("--session")); err != nil {
			return err
		}
	}
	cwd, err := absolute(cmp.Or(c.flag("--cwd"), "."))
	if err != nil {
		return err
	}
	cwd, err = session.ValidateWorkingDirectory(cwd)
	if err != nil {
		return UsageError{Err: err}
	}
	model := c.flag("--model")
	if model == "" {
		model, err = c.store.GetSetting(c.ctx, constants.SettingDefaultModel)
		if err != nil {
			return err
		}
	}
	if model == "" {
		return invalid("select a default model or pass --model")
	}
	if strings.HasPrefix(model, "acp:") {
		return invalid("run requires a local model configuration")
	}
	if _, err = c.store.GetLLMConfigByID(c.ctx, model); err != nil {
		return err
	}
	effort := c.flag("--effort")
	if effort == "" {
		effort, err = c.store.GetSetting(c.ctx, constants.SettingThinkingLevel)
		if err != nil {
			return err
		}
	}
	effort = llm.NormalizeThinkingLevel(effort)
	if effort == "" {
		return invalid("invalid reasoning effort")
	}
	prompt, err := c.input()
	if err != nil {
		return err
	}
	if len(c.args) > 0 {
		if prompt != "" {
			prompt = "\n\n" + prompt
		}
		prompt = c.args[0] + prompt
	}
	if strings.TrimSpace(prompt) == "" {
		return invalid("provide a prompt or pipe input to run")
	}
	h, release, err := c.host(cwd)
	if err != nil {
		return err
	}
	defer release()
	s, err := c.selectSession(h)
	if err != nil {
		return err
	}
	if s.ID == "" {
		return errors.New("host did not return a session")
	}
	params := url.Values{"approval": {approval}, "sandbox": {mode}}
	endpoint := "ws://" + h.state.Address + "/ws/run?" + params.Encode()
	conn, resp, err := websocket.DefaultDialer.DialContext(c.ctx, endpoint, h.headers())
	if err != nil {
		if resp != nil {
			resp.Body.Close()
			if resp.StatusCode == 404 {
				return errors.New("running host does not support run; restart it and retry")
			}
		}
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(c.ctx, func() { conn.Close() })
	defer stop()
	if err = conn.WriteJSON(map[string]string{"type": "chat", "sessionId": s.ID, "modelId": model, "thinkingLevel": effort, "content": prompt}); err != nil {
		return err
	}
	return c.stream(conn, s.ID, format, approval)
}

type event struct {
	Type             string `json:"type"`
	SessionID        string `json:"sessionId,omitempty"`
	TurnID           string `json:"turnId,omitempty"`
	Content          string `json:"content,omitempty"`
	Answer           string `json:"answer,omitempty"`
	Interrupted      bool   `json:"isInterrupted,omitempty"`
	ToolName         string `json:"toolName,omitempty"`
	ToolCallID       string `json:"toolCallId,omitempty"`
	RequiresApproval bool   `json:"requiresApproval,omitempty"`
	Error            string `json:"error,omitempty"`
}

func (c *invocation) stream(conn *websocket.Conn, sessionID, format, approval string) error {
	enc := json.NewEncoder(c.Stdout)
	wrote, newline := false, false
	reader := bufio.NewReader(c.Stdin)
	for {
		var incoming struct {
			event
			Params       map[string]any `json:"params"`
			Command      string         `json:"command"`
			ReviewStatus string         `json:"reviewStatus"`
		}
		if err := conn.ReadJSON(&incoming); err != nil {
			return err
		}
		e := incoming.event
		if e.SessionID != "" && e.SessionID != sessionID {
			continue
		}
		switch e.Type {
		case "session", "start", "chunk", "done", "error", "tool_call_start", "tool_call_result", "tool_call_approval_required", "model_retry":
		default:
			continue
		}
		if e.Type == "error" {
			if c.has("--reveal") {
				return errors.New(e.Error)
			}
			return errors.New("chat failed (use --reveal for host error details)")
		}
		// Do not print raw event payloads: they include tool parameters, commands,
		// the original prompt, private reasoning and unfiltered tool output.
		e.Error = ""
		e.Answer = domain.StripContentMarkers(e.Answer)
		if format == "jsonl" {
			if err := enc.Encode(e); err != nil {
				return err
			}
		}
		if e.RequiresApproval && incoming.ReviewStatus != "reviewing" && (e.Type == "tool_call_start" || e.Type == "tool_call_approval_required") {
			if err := c.approve(conn, reader, e, approval, incoming.Command, incoming.Params); err != nil {
				return err
			}
		}
		if format == "text" && e.Type == "chunk" && e.Content != "" {
			if _, err := io.WriteString(c.Stdout, e.Content); err != nil {
				return err
			}
			wrote = true
			newline = strings.HasSuffix(e.Content, "\n")
		}
		if e.Type != "done" {
			continue
		}
		if e.Interrupted {
			return errors.New("turn interrupted")
		}
		if format == "json" {
			return enc.Encode(e)
		}
		if format == "text" {
			if !wrote {
				return c.output(e.Answer)
			}
			if !newline {
				_, err := fmt.Fprintln(c.Stdout)
				return err
			}
		}
		return nil
	}
}

func (c *invocation) approve(conn *websocket.Conn, reader *bufio.Reader, e event, approval, command string, params map[string]any) error {
	response := map[string]any{"type": "tool_approve", "toolCallId": e.ToolCallID, "sessionId": e.SessionID, "approved": false}
	if e.ToolName == constants.RequestSecretTool {
		response["type"] = "secret_submit"
	} else if approval == "ask" && e.ToolName != constants.AskQuestionsTool {
		if f, ok := c.Stdin.(*os.File); ok {
			if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
				if !c.has("--reveal") {
					redact(params)
				}
				details, _ := json.Marshal(params)
				fmt.Fprintf(c.Stderr, "Allow %q %q %s? [y/N] ", e.ToolName, command, details)
				answer, err := c.readInput(func() (string, error) { return reader.ReadString('\n') })
				if err != nil && !errors.Is(err, io.EOF) {
					return err
				}
				response["approved"] = strings.EqualFold(strings.TrimSpace(answer), "y")
			}
		}
	}
	if response["approved"] == false {
		fmt.Fprintf(c.Stderr, "Denied approval for %s\n", e.ToolName)
	}
	return conn.WriteJSON(response)
}
