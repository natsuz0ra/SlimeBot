package tools

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"slimebot/internal/constants"
)

const (
	SecretValueField = "value"
	MaxSecretFields  = 8
	MaxSecretBytes   = 16 * 1024 // Per value, in UTF-8 bytes.
)

var secretFieldName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]{0,63}$`)

type SecretField struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder,omitempty"`
	Sensitive   *bool  `json:"sensitive,omitempty"`
	Required    *bool  `json:"required,omitempty"`
}

func (f SecretField) IsRequired() bool { return f.Required == nil || *f.Required }

type SecretRequest struct {
	Label       string
	Reason      string
	Placeholder string
	URL         string
	Fields      []SecretField
}

// SecretPayload owns the mutable value buffers. The receiver must clear them.
type SecretPayload map[string][]byte

func (p SecretPayload) Clear() {
	for _, value := range p {
		clear(value)
	}
	clear(p)
}

func (r SecretRequest) ValidatePayload(p SecretPayload) bool {
	if len(r.Fields) == 0 {
		return len(p) == 1 && validSecretValue(p[SecretValueField])
	}
	known, provided := 0, 0
	for _, field := range r.Fields {
		value, present := p[field.Name]
		if present {
			known++
		}
		if !field.IsRequired() && len(value) == 0 {
			continue
		}
		if !validSecretValue(value) {
			return false
		}
		provided++
	}
	return known == len(p) && provided > 0
}

func validSecretValue(value []byte) bool { return len(value) > 0 && len(value) <= MaxSecretBytes }

func ParseSecretRequest(params map[string]any) (SecretRequest, error) {
	var request SecretRequest
	for _, field := range []struct {
		key      string
		target   *string
		required bool
	}{
		{"label", &request.Label, true}, {"reason", &request.Reason, true},
		{"placeholder", &request.Placeholder, false}, {"url", &request.URL, false},
	} {
		raw, present := params[field.key]
		if !present && !field.required {
			continue
		}
		value, ok := raw.(string)
		value = strings.TrimSpace(value)
		if !ok || field.required && value == "" {
			return request, fmt.Errorf("%s must be a non-empty string", field.key)
		}
		*field.target = value
	}
	if request.URL != "" {
		link, err := url.Parse(request.URL)
		if err != nil || link.Hostname() == "" || link.User != nil ||
			(link.Scheme != "http" && link.Scheme != "https") || strings.ContainsAny(request.URL, "\\") ||
			strings.ContainsFunc(request.URL, unicode.IsSpace) {
			return request, errors.New("url must be an HTTP or HTTPS URL with a host and no embedded credentials")
		}
	}
	if _, ok := params["fields"]; ok {
		_, err := decodeParamInto(params, "fields", &request.Fields)
		if err != nil || len(request.Fields) == 0 || len(request.Fields) > MaxSecretFields {
			return request, fmt.Errorf("fields must be a JSON array containing 1 to %d fields", MaxSecretFields)
		}
		seen := make(map[string]bool, len(request.Fields))
		for i := range request.Fields {
			field := &request.Fields[i]
			field.Label = strings.TrimSpace(field.Label)
			if !secretFieldName.MatchString(field.Name) || field.Label == "" || seen[field.Name] {
				return request, fmt.Errorf("field %d requires a unique identifier and non-empty label", i+1)
			}
			seen[field.Name] = true
		}
	}
	return request, nil
}

type requestSecretTool struct{}

func init() { Register(&requestSecretTool{}) }

func (*requestSecretTool) Name() string { return constants.RequestSecretTool }

func (*requestSecretTool) Description() string {
	return "Always request passwords (including sudo), API keys, tokens, PINs, and pairing codes via this sensitive form. Never ask in chat. Returns only temporary file paths and status. Read the file directly in the authorized command. Never print, inspect, or copy secrets into chat, tool arguments, or logs."
}

func (t *requestSecretTool) Commands() []Command {
	return []Command{{
		Name:        "request",
		Description: t.Description(),
		Params: []CommandParam{
			{Name: "label", Required: true, Description: "Short human-readable credential title."},
			{Name: "reason", Required: true, Description: "Why the credential is needed and how it will be used."},
			{Name: "placeholder", Description: "Optional input hint for a single value."},
			{Name: "url", Description: "Optional HTTP(S) URL where the user can retrieve or create the credential."},
			{Name: "fields", Description: "Optional list of 1 to 8 uniquely named fields. Each defaults to required and sensitive. Set required to false for optional fields. Omitted values have no file.",
				Schema: map[string]any{
					"type": "array", "minItems": 1, "maxItems": MaxSecretFields,
					"items": map[string]any{
						"type": "object", "required": []string{"name", "label"},
						"properties": map[string]any{
							"name":        map[string]any{"type": "string", "pattern": secretFieldName.String()},
							"label":       map[string]any{"type": "string"},
							"placeholder": map[string]any{"type": "string"},
							"required":    map[string]any{"type": "boolean"},
							"sensitive":   map[string]any{"type": "boolean"},
						},
					},
				}},
		},
	}}
}

func (*requestSecretTool) Execute(_ context.Context, command string, params map[string]any) (*ExecuteResult, error) {
	if command != "request" {
		return nil, errors.New("request_secret requires the request command")
	}
	if _, err := ParseSecretRequest(params); err != nil {
		return nil, err
	}
	return &ExecuteResult{Output: "Secret request validated. Waiting for user input."}, nil
}
