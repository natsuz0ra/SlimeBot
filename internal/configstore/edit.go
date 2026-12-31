package configstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"slimebot/internal/apperrors"
	"slimebot/internal/mcp"
	"slimebot/internal/services/llm"
)

// schemaNode covers the structural constraints used by the embedded schema.
// Additional fields are intentionally allowed for external configuration managers.
type schemaNode struct {
	Ref        string                 `json:"$ref"`
	Defs       map[string]*schemaNode `json:"$defs"`
	Type       string                 `json:"type"`
	Properties map[string]*schemaNode `json:"properties"`
	Additional *schemaNode            `json:"additionalProperties"`
	Items      *schemaNode            `json:"items"`
	Enum       []string               `json:"enum"`
	Const      json.Number            `json:"const"`
	MaxLength  int                    `json:"maxLength"`
}

func (root *schemaNode) resolve(n *schemaNode) *schemaNode {
	if n != nil && n.Ref != "" {
		return root.Defs[strings.TrimPrefix(n.Ref, "#/$defs/")]
	}
	return n
}

func (root *schemaNode) child(n *schemaNode, k string) *schemaNode {
	if n == nil {
		return nil
	}
	next := n.Properties[k]
	if next == nil {
		next = n.Additional
	}
	return root.resolve(next)
}

func (root *schemaNode) validate(n *schemaNode, path string, v any) error {
	if n == nil {
		return nil
	}
	if n.Const != "" && v != n.Const {
		return fmt.Errorf("%s must be %s", path, n.Const)
	}
	if n.Enum != nil {
		s, ok := v.(string)
		if !ok || !slices.Contains(n.Enum, s) {
			return fmt.Errorf("%s must be one of %v", path, n.Enum)
		}
	}
	switch val := v.(type) {
	case map[string]any:
		if n.Type != "object" {
			break
		}
		for k, item := range val {
			if err := root.validate(root.child(n, k), path+"."+k, item); err != nil {
				return err
			}
		}
		return nil
	case []any:
		if n.Type != "array" {
			break
		}
		for i, item := range val {
			if err := root.validate(root.resolve(n.Items), fmt.Sprintf("%s[%d]", path, i), item); err != nil {
				return err
			}
		}
		return nil
	case json.Number:
		if _, err := val.Int64(); n.Type == "number" || n.Type == "integer" && err == nil || n.Const != "" {
			return nil
		}
	case bool:
		if n.Type == "boolean" {
			return nil
		}
	case string:
		if n.MaxLength > 0 && utf8.RuneCountInString(val) > n.MaxLength {
			return fmt.Errorf("%s is too long", path)
		}
		if n.Type == "string" || len(n.Enum) > 0 {
			return nil
		}
	}
	return fmt.Errorf("%s must be %s", path, n.Type)
}

func decodeValue(data []byte) (any, error) {
	var v any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	err := decoder.Decode(&v)
	return v, err
}

func validate(root *schemaNode, data []byte) error {
	doc, err := decodeDocument(data)
	if err != nil {
		return err
	}
	value, err := decodeValue(data)
	if err != nil {
		return err
	}
	if err = root.validate(root, "config", value); err != nil {
		return err
	}
	if llm.NormalizeThinkingLevel(doc.ThinkingLevel) == "" {
		return fmt.Errorf("invalid thinkingLevel")
	}
	for k, entry := range doc.Models {
		if _, ok := doc.Providers[entry.ProviderID]; entry.ProviderID != "" && !ok {
			return fmt.Errorf("models.%s references an unknown provider", k)
		}
		if entry.ContextSize < 0 {
			return fmt.Errorf("models.%s has invalid contextSize", k)
		}
	}
	for k, fields := range doc.MCPServers {
		if _, err := mcp.ParseAndValidateConfig(string(jsonValue(fields))); err != nil {
			return fmt.Errorf("mcpServers.%s: %w", k, err)
		}
	}
	return nil
}

func Validate(data []byte) error {
	var root schemaNode
	if err := json.Unmarshal(schema, &root); err != nil {
		return err
	}
	return validate(&root, data)
}

// EditJSON preserves unknown nested fields and exact numbers. The file is only
// replaced if validation passes and no other writer has changed it meanwhile.
func (s *Store) EditJSON(ctx context.Context, edit func(map[string]any) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, previous, err := s.load(true)
	if err != nil {
		return err
	}
	value, err := decodeValue(previous)
	if err != nil {
		return err
	}
	if err = edit(value.(map[string]any)); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err = Validate(data); err != nil {
		return fmt.Errorf("%w: %v", apperrors.ErrInvalidInput, err)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return s.replace(append(data, '\n'), previous)
}

// EditFile stages external edits separately, including repairs of malformed
// JSON. Never replace the original on an editor failure or a concurrent edit.
func EditFile(ctx context.Context, path string, edit func(string) error) error {
	if strings.EqualFold(filepath.Base(path), "config.schema.json") {
		return fmt.Errorf("%w: reserved schema path", apperrors.ErrInvalidInput)
	}
	previous, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".slimebot-edit-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(previous)
	if err = temp.Close(); writeErr != nil {
		return writeErr
	} else if err != nil {
		return err
	}
	if err = edit(temp.Name()); err != nil {
		return err
	}
	next, err := os.ReadFile(temp.Name())
	if err != nil {
		return err
	}
	if err = Validate(next); err != nil {
		return fmt.Errorf("%w: %v", apperrors.ErrInvalidInput, err)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return (&Store{path: path}).replace(next, previous)
}

// ParseValue accepts unquoted strings for string fields, including numeric IDs.
func ParseValue(path []string, raw string) (any, error) {
	var root schemaNode
	if err := json.Unmarshal(schema, &root); err != nil {
		return nil, err
	}
	n := &root
	for _, key := range path {
		n = root.child(n, key)
	}
	if n != nil && (n.Type == "string" || n.Enum != nil) && !strings.HasPrefix(raw, "\"") {
		return raw, nil
	}
	if json.Valid([]byte(raw)) {
		return decodeValue([]byte(raw))
	}
	return raw, nil
}
