package computer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

const (
	sessionIdle    = 10 * time.Minute
	requestTimeout = 30 * time.Second
)

type toolSchema struct {
	Properties map[string]json.RawMessage `json:"properties"`
}

type toolInfo struct {
	Name   string     `json:"name"`
	Schema toolSchema `json:"inputSchema"`
}

type MCPSession struct {
	gate       chan struct{}
	resolve    func() binaryInfo
	config     func() Config
	running    atomic.Pointer[mcpProcess]
	command    func(context.Context, string, ...string) *exec.Cmd
	prepare    func(context.Context, binaryInfo, Config) error
	proc       *mcpProcess
	binary     string
	settings   Config
	timer      *time.Timer
	generation uint64
	closed     bool
}

func newMCPSession(resolve func() binaryInfo, config func() Config) *MCPSession {
	return &MCPSession{gate: make(chan struct{}, 1), resolve: resolve, config: config, command: driverCommand}
}

func (s *MCPSession) lock(ctx context.Context) error {
	select {
	case s.gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			s.unlock()
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *MCPSession) unlock() { <-s.gate }

func (s *MCPSession) stop() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if s.proc != nil {
		s.proc.close()
		s.proc = nil
	}
	s.running.Store(nil)
}

func (s *MCPSession) isRunning() bool {
	p := s.running.Load()
	return p != nil && p.alive()
}

func (s *MCPSession) Close() {
	_ = s.lock(context.Background())
	defer s.unlock()
	s.closed = true
	s.stop()
}

func (s *MCPSession) reset(ctx context.Context, change func() error) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.unlock()
	s.stop()
	return change()
}

func (s *MCPSession) touch() {
	if s.timer != nil {
		s.timer.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(sessionIdle, func() {
		_ = s.lock(context.Background())
		defer s.unlock()
		if s.timer == timer {
			s.stop()
		}
	})
	s.timer = timer
}

func driverEnv(telemetry bool) []string {
	allowed := map[string]bool{
		"PATH": true, "HOME": true, "USERPROFILE": true, "APPDATA": true,
		"LOCALAPPDATA": true, "SYSTEMROOT": true, "WINDIR": true, "TEMP": true,
		"TMP": true, "TMPDIR": true, "DISPLAY": true, "XAUTHORITY": true,
		"WAYLAND_DISPLAY": true, "XDG_RUNTIME_DIR": true, "XDG_SESSION_TYPE": true,
		"XDG_CURRENT_DESKTOP": true, "DBUS_SESSION_BUS_ADDRESS": true, "LANG": true,
	}
	env := make([]string, 0, len(allowed)+1)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		// LC_* is a family of locale variables, not a credential exception.
		if allowed[key] || (strings.HasPrefix(key, "LC_") && !sensitiveEnv(key)) {
			env = append(env, entry)
		}
	}
	if !telemetry {
		env = append(env, "CUA_DRIVER_RS_TELEMETRY_ENABLED=0")
	} else {
		env = append(env, "CUA_DRIVER_RS_TELEMETRY_ENABLED=1")
	}
	return env
}

func sensitiveEnv(key string) bool {
	for _, suffix := range []string{"_KEY", "_TOKEN", "_SECRET", "_PASSWORD"} {
		if strings.HasSuffix(key, suffix) {
			return true
		}
	}
	return false
}

func readManifest(ctx context.Context, binary string) (manifest, error) {
	return probeManifest(ctx, binary, driverCommand)
}

func probeManifest(ctx context.Context, binary string, command func(context.Context, string, ...string) *exec.Cmd) (manifest, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := command(ctx, binary, "manifest")
	cmd.Env = driverEnv(false)
	out, err := cmd.Output()
	if err != nil {
		return manifest{}, fmt.Errorf("run cua-driver manifest: %w", errors.Join(err, ctx.Err()))
	}
	var contract manifest
	if err := json.Unmarshal(out, &contract); err != nil {
		return manifest{}, fmt.Errorf("decode cua-driver manifest: %w", err)
	}
	if !driverVersion.MatchString(contract.Version) {
		return manifest{}, fmt.Errorf("cua-driver manifest reports version %q; 0.20.0 or newer is required", contract.Version)
	}
	if compareVersions(contract.Version, "0.20.0") < 0 {
		return contract, fmt.Errorf("cua-driver %s is too old; 0.20.0 or newer is required", contract.Version)
	}
	return contract, nil
}

func (s *MCPSession) connect(ctx context.Context) (*mcpProcess, error) {
	if s.closed {
		return nil, errors.New("computer service is closed")
	}
	binary, config := s.resolve(), s.config()
	if binary.Path == "" {
		return nil, ErrNotInstalled
	}
	if _, err := os.Stat(binary.Path); errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotInstalled
	}
	if s.proc != nil {
		if s.binary == binary.Path && s.settings.NoOverlay == config.NoOverlay && s.settings.Telemetry == config.Telemetry && s.proc.alive() {
			return s.proc, nil
		}
		s.stop()
	}
	contract, err := probeManifest(ctx, binary.Path, s.command)
	if err != nil {
		return nil, err
	}
	args := contract.MCP.Args
	if len(args) == 0 {
		args = []string{"mcp"}
	}
	if config.NoOverlay {
		helpCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		cmd := s.command(helpCtx, binary.Path, "--help")
		cmd.Env = driverEnv(false)
		help, _ := cmd.Output()
		cancel()
		if strings.Contains(string(help), "--no-overlay") {
			args = append(args, "--no-overlay")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.prepare != nil && binary.Source == "managed" {
		if err := s.prepare(ctx, binary, config); err != nil {
			return nil, err
		}
	}
	cmd := s.command(context.Background(), binary.Path, args...)
	cmd.Env = driverEnv(config.Telemetry)
	p, err := launchMCP(cmd)
	if err != nil {
		return nil, err
	}
	if err := p.initialize(ctx); err != nil {
		p.close()
		return nil, err
	}
	s.proc, s.binary, s.settings = p, binary.Path, config
	s.generation++
	s.running.Store(p)
	return p, nil
}

func (s *MCPSession) inspect(ctx context.Context) (map[string]toolSchema, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := s.lock(ctx); err != nil {
		return nil, err
	}
	defer s.unlock()
	p, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	s.touch()
	return maps.Clone(p.tools), nil
}

func readOnlyCall(name string) bool {
	switch name {
	case "list_windows", "list_apps", "get_window_state", "get_desktop_state", "health_report":
		return true
	default:
		return false
	}
}

func (s *MCPSession) call(ctx context.Context, label, name string, args map[string]any, expected uint64) (ActionResult, error) {
	if err := s.lock(ctx); err != nil {
		return ActionResult{}, err
	}
	defer s.unlock()
	read := readOnlyCall(name)
	restartLabel := false
	for attempt := 0; ; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, requestTimeout)
		p, err := s.connect(attemptCtx)
		if err != nil {
			cancel()
			return ActionResult{}, err
		}
		if expected != 0 && expected != s.generation {
			cancel()
			s.touch()
			return ActionResult{}, &DriverError{Code: "snapshot_expired", Message: "The desktop connection changed. Observe again before acting."}
		}
		if _, supported := p.tools["start_session"]; restartLabel && supported {
			result, err := p.callTool(attemptCtx, label, "start_session", nil)
			if err != nil || result.IsError {
				cancel()
				s.stop()
				return ActionResult{}, &DriverError{Code: "session_ended", Message: "cua-driver could not restart its desktop session. Run computer__setup with action doctor."}
			}
		}
		result, err := p.callTool(attemptCtx, label, name, args)
		if sessionEnded(result, err) {
			s.stop()
			cancel()
			if read && attempt == 0 {
				restartLabel = true
				continue
			}
			return ActionResult{}, &DriverError{Code: "session_ended", Message: "The cua-driver session ended. Observe again before acting."}
		}
		cancel()
		var rpc *rpcError
		var rejected *DriverError
		if err == nil || errors.As(err, &rpc) || errors.As(err, &rejected) {
			result.generation = s.generation
			s.touch()
			return result, err
		}

		s.stop()
		if !read {
			return ActionResult{}, &DriverError{Code: "outcome_unknown", Message: "The connection was lost while sending a desktop action. The outcome is unknown. Re-observe before deciding whether to act again."}
		}
		if attempt == 1 || ctx.Err() != nil {
			return ActionResult{}, err
		}
	}
}

func sessionEnded(result ActionResult, err error) bool {
	var rpc *rpcError
	var detail string
	switch {
	case errors.As(err, &rpc):
		detail = rpc.Message
	case result.IsError:
		detail = string(result.Data)
		for _, block := range result.Content {
			if block.Type == "text" {
				detail += " " + block.Text
			}
		}
	default:
		return false
	}
	detail = strings.ToLower(detail)
	return strings.Contains(detail, "session ended") || strings.Contains(detail, "session_ended") ||
		(strings.Contains(detail, "start_session") && strings.Contains(detail, "session"))
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("cua-driver RPC %d: %s", e.Code, e.Message) }

type rpcResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type mcpProcess struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	replies chan rpcResponse
	stop    chan struct{}
	exited  chan struct{}
	nextID  uint64
	tools   map[string]toolSchema
}

func launchMCP(cmd *exec.Cmd) (*mcpProcess, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return nil, err
	}
	p := &mcpProcess{
		cmd: cmd, stdin: stdin, replies: make(chan rpcResponse, 1),
		stop: make(chan struct{}), exited: make(chan struct{}), tools: make(map[string]toolSchema),
	}
	go func() {
		defer close(p.exited)
		defer cmd.Wait()
		decoder := json.NewDecoder(stdout)
		for {
			var response rpcResponse
			if err := decoder.Decode(&response); err != nil {
				// A malformed stream cannot be recovered on this connection.
				stdin.Close()
				return
			}
			if len(response.ID) != 0 && (response.Result != nil || response.Error != nil) {
				select {
				case p.replies <- response:
				case <-p.stop:
					return
				}
			}
		}
	}()
	return p, nil
}

func (p *mcpProcess) alive() bool {
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

func (p *mcpProcess) close() {
	close(p.stop)
	_ = p.stdin.Close()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-p.exited:
	case <-timer.C:
		_ = p.cmd.Process.Kill()
		<-p.exited
	}
}

func (p *mcpProcess) send(ctx context.Context, message map[string]any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		_, err := p.stdin.Write(append(data, '\n'))
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *mcpProcess) request(ctx context.Context, method string, params any, out any) error {
	p.nextID++
	id := p.nextID
	responseID := fmt.Sprint(id)
	if err := p.send(ctx, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return err
	}
	handle := func(response rpcResponse) error {
		if response.Error != nil {
			return response.Error
		}
		return json.Unmarshal(response.Result, out)
	}
	for {
		select {
		case response := <-p.replies:
			if string(response.ID) == responseID {
				return handle(response)
			}
		case <-p.exited:
			// A finite-lived process can send its final response before exiting.
			select {
			case response := <-p.replies:
				if string(response.ID) == responseID {
					return handle(response)
				}
			default:
			}
			return io.ErrUnexpectedEOF
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (p *mcpProcess) initialize(ctx context.Context) error {
	var response struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := p.request(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": "SlimeBot", "version": "1"},
	}, &response); err != nil {
		return fmt.Errorf("initialize cua-driver MCP: %w", err)
	}
	if response.ProtocolVersion == "" {
		return errors.New("cua-driver MCP returned no protocol version")
	}
	if err := p.send(ctx, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		return err
	}
	params := map[string]any{}
	for {
		var page struct {
			Tools      []toolInfo `json:"tools"`
			NextCursor string     `json:"nextCursor"`
		}
		if err := p.request(ctx, "tools/list", params, &page); err != nil {
			return fmt.Errorf("discover cua-driver MCP tools: %w", err)
		}
		for _, tool := range page.Tools {
			p.tools[tool.Name] = tool.Schema
		}
		if page.NextCursor == "" {
			return nil
		}
		params["cursor"] = page.NextCursor
	}
}

func (p *mcpProcess) callTool(ctx context.Context, label, name string, args map[string]any) (ActionResult, error) {
	if name == "click" && number(args["count"]) == 2 {
		if _, supported := p.tools["click"].Properties["count"]; !supported {
			if _, supported := p.tools["double_click"]; supported {
				args = maps.Clone(args)
				delete(args, "count")
				name = "double_click"
			}
		}
	}
	params, err := p.prepareTool(label, name, args)
	if err != nil {
		return ActionResult{}, err
	}
	if _, supported := params["bring_to_front"]; args["bring_to_front"] == true && !supported {
		if args["pid"] == nil {
			return ActionResult{}, &DriverError{Code: "window_required", Message: "Bringing an app to the foreground requires a window snapshot."}
		}
		focus, err := p.prepareTool(label, "bring_to_front", map[string]any{"pid": args["pid"], "window_id": args["window_id"]})
		if err != nil {
			return ActionResult{}, err
		}
		result, err := p.invokeTool(ctx, "bring_to_front", focus)
		if err != nil || !desktopResult(result).OK {
			return result, err
		}
	}
	return p.invokeTool(ctx, name, params)
}

func (p *mcpProcess) prepareTool(label, name string, args map[string]any) (map[string]any, error) {
	schema, ok := p.tools[name]
	if !ok {
		return nil, &DriverError{Code: "driver_tool_unsupported", Message: "This cua-driver version does not support " + name + "."}
	}
	if _, supported := schema.Properties["delivery_mode"]; !supported && args["delivery_mode"] == "foreground" {
		return nil, &DriverError{Code: "foreground_unsupported", Message: "This cua-driver tool does not support foreground delivery."}
	}
	params := make(map[string]any, len(args)+1)
	for key, value := range args {
		_, supported := schema.Properties[key]
		if !supported && key == "modifier" {
			key = "modifiers"
			_, supported = schema.Properties[key]
		}
		if supported {
			params[key] = value
		} else if key == "element_token" || (key == "count" && number(value) > 1) || key == "scope" ||
			(key == "button" && value != "left") || key == "modifiers" {
			return nil, &DriverError{Code: "driver_argument_unsupported", Message: "This cua-driver tool does not support the requested " + key + "."}
		}
	}
	if _, supported := schema.Properties["session"]; supported && label != "" {
		params["session"] = label
	}
	return params, nil
}

func (p *mcpProcess) invokeTool(ctx context.Context, name string, params map[string]any) (ActionResult, error) {
	var result ActionResult
	err := p.request(ctx, "tools/call", map[string]any{"name": name, "arguments": params}, &result)
	return result, err
}
