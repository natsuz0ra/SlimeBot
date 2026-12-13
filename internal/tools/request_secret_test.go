package tools

import "testing"

func TestRequestSecretValidation(t *testing.T) {
	tool := &requestSecretTool{}
	for _, tc := range []struct {
		name   string
		params map[string]any
		valid  bool
	}{
		{"single", map[string]any{"label": "Token", "reason": "Authenticate", "url": "https://example.com/tokens"}, true},
		{"fields", map[string]any{"label": "Login", "reason": "Authenticate", "fields": []any{
			map[string]any{"name": "username", "label": "User", "sensitive": false},
			map[string]any{"name": "password", "label": "Password"},
		}}, true},
		{"missing reason", map[string]any{"label": "Token"}, false},
		{"invalid scheme", map[string]any{"label": "Token", "reason": "Sign in", "url": "javascript:alert(1)"}, false},
		{"missing host", map[string]any{"label": "Token", "reason": "Sign in", "url": "https:///example.com"}, false},
		{"embedded credentials", map[string]any{"label": "Token", "reason": "Sign in", "url": "http://user:pass@example.com"}, false},
		{"repeated field", map[string]any{"label": "Login", "reason": "Sign in", "fields": `[{"name":"id","label":"User"},{"name":"id","label":"Password"}]`}, false},
		{"unsafe field name", map[string]any{"label": "Login", "reason": "Sign in", "fields": `[{"name":"../password","label":"Password"}]`}, false},
		{"invalid sensitive flag", map[string]any{"label": "Login", "reason": "Sign in", "fields": `[{"name":"password","label":"Password","sensitive":"true"}]`}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tool.Execute(t.Context(), "request", tc.params)
			if (err == nil) != tc.valid {
				t.Fatalf("unexpected validation result: %v", err)
			}
		})
	}
	if _, err := tool.Execute(t.Context(), "save", nil); err == nil {
		t.Fatal("accepted an unsupported command")
	}
}
