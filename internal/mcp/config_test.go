package mcp

import (
	"bufio"
	"fmt"
	"os"
	"testing"
)

func TestParseAndValidateConfig_Stdio(t *testing.T) {
	cfg, err := ParseAndValidateConfig(`{"command":"python","args":["-m","demo"]}`)
	if err != nil {
		t.Fatalf("expected nil err, got %v", err)
	}
	if cfg.Transport != "stdio" {
		t.Fatalf("expected stdio transport, got %s", cfg.Transport)
	}
	if cfg.Command != "python" {
		t.Fatalf("unexpected command: %s", cfg.Command)
	}
}

func TestParseAndValidateConfig_HTTP(t *testing.T) {
	cfg, err := ParseAndValidateConfig(`{"transport":"streamable_http","url":"https://example.com/mcp"}`)
	if err != nil {
		t.Fatalf("expected nil err, got %v", err)
	}
	if cfg.URL == "" {
		t.Fatalf("expected url not empty")
	}
}

func TestParseAndValidateConfigInfersTransport(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{`{"type":"sse","url":"https://example.com/mcp"}`, "sse"},
		{`{"type":"http","url":"https://example.com/mcp","command":"unused"}`, "streamable_http"},
		{`{"type":"streamable_http","url":"https://example.com/mcp"}`, "streamable_http"},
		{`{"type":"stdio","command":"demo"}`, "stdio"},
		{`{"type":"sse","transport":"stdio","command":"demo"}`, "stdio"},
		{`{"url":"https://example.com/mcp"}`, "streamable_http"},
		{`{"transport":"sse","url":"https://example.com/mcp"}`, "sse"},
		{`{"command":"demo","url":"https://example.com/mcp"}`, "stdio"},
	} {
		cfg, err := ParseAndValidateConfig(tc.raw)
		if err != nil || cfg.Transport != tc.want {
			t.Fatalf("parse %s: got %+v, %v, want %s", tc.raw, cfg, err, tc.want)
		}
	}
}

func TestStdioClientInheritsAndOverridesEnvironment(t *testing.T) {
	t.Setenv("SLIMEBOT_MCP_TEST_INHERITED", "parent")
	t.Setenv("SLIMEBOT_MCP_TEST_OVERRIDE", "old")
	t.Setenv("SLIMEBOT_PRIVACY_MAPPING_KEY", "must-not-inherit")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client, err := newStdioClient(t.Context(), &ServerConfig{
		Command: executable,
		Args:    []string{"-test.run=^TestStdioEnvironmentHelper$"},
		Env: map[string]string{
			"SLIMEBOT_MCP_TEST_HELPER":   "1",
			"SLIMEBOT_MCP_TEST_OVERRIDE": "new",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
}

func TestStdioEnvironmentHelper(t *testing.T) {
	if os.Getenv("SLIMEBOT_MCP_TEST_HELPER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		os.Exit(2)
	}
	if os.Getenv("SLIMEBOT_MCP_TEST_INHERITED") != "parent" || os.Getenv("SLIMEBOT_MCP_TEST_OVERRIDE") != "new" || os.Getenv("SLIMEBOT_PRIVACY_MAPPING_KEY") != "" {
		fmt.Println(`{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"incorrect child environment"}}`)
		os.Exit(2)
	}
	fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{}}`)
	scanner.Scan() // Consume the initialized notification before exiting.
	os.Exit(0)
}
