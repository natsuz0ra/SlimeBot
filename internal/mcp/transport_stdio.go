package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"

	sbruntime "slimebot/internal/runtime"
)

type stdioClient struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	reader *bufio.Reader

	mu        sync.Mutex
	closeOnce sync.Once
	id        int64
}

// newStdioClient starts an MCP subprocess and completes the initialize handshake.
func newStdioClient(ctx context.Context, cfg *ServerConfig) (Client, error) {
	ctx, cancel := context.WithTimeout(ctx, cfg.requestTimeout())
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	command := strings.TrimSpace(cfg.Command)
	if command == "" {
		return nil, fmt.Errorf("stdio command is required")
	}

	cmd := exec.Command(command, cfg.Args...)
	sbruntime.HideConsoleWindow(cmd)
	// Offline MCP probes do not pass through the application core, which
	// normally removes this key before starting tools.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(key, "SLIMEBOT_PRIVACY_MAPPING_KEY")
	})
	for key, value := range cfg.Env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	client := &stdioClient{
		cmd:    cmd,
		stdin:  stdin,
		stdout: stdout,
		reader: bufio.NewReader(stdout),
	}
	if err := client.initialize(ctx); err != nil {
		_ = client.Close()
		return nil, err
	}
	return client, nil
}

// initialize runs MCP initialize and sends initialized.
func (c *stdioClient) initialize(ctx context.Context) error {
	_, err := c.request(ctx, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "slimebot",
			"version": "1.2",
		},
	})
	if err != nil {
		return fmt.Errorf("initialize failed: %w", err)
	}
	return c.notify(ctx, "notifications/initialized", map[string]any{})
}

// request sends one JSON-RPC over stdio and reads the matching response.
func (c *stdioClient) request(ctx context.Context, method string, params map[string]any) (_ map[string]any, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	finish := c.cancelOnDone(ctx)
	defer finish(&err)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	c.id++
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      c.id,
		"method":  method,
		"params":  params,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if _, err := c.stdin.Write(body); err != nil {
		return nil, err
	}
	if _, err := io.WriteString(c.stdin, "\n"); err != nil {
		return nil, err
	}

	if c.reader == nil {
		c.reader = bufio.NewReader(c.stdout)
	}
	respRaw, err := readRPCMessage(c.reader)
	if err != nil {
		return nil, err
	}
	var rpc map[string]any
	if err := json.Unmarshal(respRaw, &rpc); err != nil {
		return nil, err
	}
	// Match HTTP transport: surface RPC-level error objects first.
	if errObj, ok := rpc["error"]; ok && errObj != nil {
		return nil, fmt.Errorf("mcp rpc error: %v", errObj)
	}
	result, _ := rpc["result"].(map[string]any)
	return result, nil
}

// notify sends one JSON-RPC notification over stdio without waiting for a response.
func (c *stdioClient) notify(ctx context.Context, method string, params map[string]any) (err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	finish := c.cancelOnDone(ctx)
	defer finish(&err)
	if err := ctx.Err(); err != nil {
		return err
	}

	payload := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := c.stdin.Write(body); err != nil {
		return err
	}
	_, err = io.WriteString(c.stdin, "\n")
	return err
}

// cancelOnDone interrupts both reads and writes. A canceled request cannot
// leave a pending response on a connection that another request might reuse.
func (c *stdioClient) cancelOnDone(ctx context.Context) func(*error) {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = c.Close()
		close(done)
	})
	return func(err *error) {
		if !stop() {
			<-done
			*err = ctx.Err()
		}
	}
}

func readRPCMessage(reader *bufio.Reader) ([]byte, error) {
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		return []byte(line), nil
	}
}

// ListTools fetches tools from the MCP server into the internal Tool shape.
func (c *stdioClient) ListTools(ctx context.Context) ([]Tool, error) {
	result, err := c.request(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	return parseTools(result), nil
}

// CallTool invokes a tool and returns a normalized CallResult.
func (c *stdioClient) CallTool(ctx context.Context, name string, arguments map[string]any) (*CallResult, error) {
	result, err := c.request(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": arguments,
	})
	if err != nil {
		return nil, err
	}
	return parseCallResult(result), nil
}

// Close closes stdio and terminates the child process to avoid zombies.
func (c *stdioClient) Close() error {
	c.closeOnce.Do(func() {
		if c.cmd != nil {
			_ = c.cmd.Process.Kill()
		}
		if c.stdin != nil {
			_ = c.stdin.Close()
		}
		if c.stdout != nil {
			_ = c.stdout.Close()
		}
		if c.cmd != nil {
			_ = c.cmd.Wait()
		}
	})
	return nil
}
