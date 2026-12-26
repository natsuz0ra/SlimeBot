package gemini

import (
	"encoding/json"
	"fmt"
	"mime"
	"path/filepath"
	"strconv"
	"strings"

	"slimebot/internal/domain"
	"slimebot/internal/services/llm"
)

type content struct {
	Role  string `json:"role,omitempty"`
	Parts []part `json:"parts"`
}

type part struct {
	Text             string            `json:"text,omitempty"`
	Thought          bool              `json:"thought,omitempty"`
	ThoughtSignature string            `json:"thoughtSignature,omitempty"`
	InlineData       *inlineData       `json:"inlineData,omitempty"`
	FunctionCall     *functionCall     `json:"functionCall,omitempty"`
	FunctionResponse *functionResponse `json:"functionResponse,omitempty"`
}

type inlineData struct {
	MIMEType string `json:"mimeType"`
	Data     string `json:"data"`
}

type functionCall struct {
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

type functionResponse struct {
	ID       string         `json:"id,omitempty"`
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type declaration struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type tool struct {
	FunctionDeclarations []declaration `json:"functionDeclarations,omitempty"`
	GoogleSearch         *struct{}     `json:"google_search,omitempty"`
}

func buildContents(messages []llm.ChatMessage) (system content, contents []content, lastCallNumber int, err error) {
	calls := make(map[string]llm.ToolCallInfo)
	for _, message := range messages {
		var parts []part
		if message.Role == "tool" {
			call, found := calls[message.ToolCallID]
			if !found {
				return system, nil, 0, fmt.Errorf("Gemini tool result has no matching call %q", message.ToolCallID)
			}
			var response map[string]any
			if json.Unmarshal([]byte(message.Content), &response) != nil || response == nil {
				response = map[string]any{"result": message.Content}
			}
			parts = append(parts, part{FunctionResponse: &functionResponse{ID: call.ProviderCallID, Name: call.Name, Response: response}})
		} else {
			parts, err = messageParts(message)
			if err != nil {
				return system, nil, 0, err
			}
		}
		role := "user"
		switch message.Role {
		case "system", "developer":
			system.Parts = append(system.Parts, parts...)
			continue
		case "assistant":
			role = "model"
			for _, call := range message.ToolCalls {
				calls[call.ID] = call
				if n, err := strconv.Atoi(strings.TrimPrefix(call.ID, "call_")); err == nil {
					lastCallNumber = max(lastCallNumber, n)
				}
				args := json.RawMessage(domain.WireToolArguments(call.Arguments))
				parts = append(parts, part{
					FunctionCall:     &functionCall{ID: call.ProviderCallID, Name: call.Name, Args: args},
					ThoughtSignature: call.ThoughtSignature,
				})
			}
		}
		if len(parts) == 0 {
			continue
		}
		if n := len(contents); n > 0 && contents[n-1].Role == role {
			contents[n-1].Parts = append(contents[n-1].Parts, parts...)
		} else {
			contents = append(contents, content{Role: role, Parts: parts})
		}
	}
	return system, contents, lastCallNumber, nil
}

func messageParts(message llm.ChatMessage) ([]part, error) {
	if len(message.ContentParts) == 0 {
		if message.Content == "" {
			return nil, nil
		}
		return []part{{Text: message.Content}}, nil
	}
	parts := make([]part, 0, len(message.ContentParts))
	for _, item := range message.ContentParts {
		var next part
		switch item.Type {
		case llm.ChatMessageContentPartTypeText:
			if item.Text == "" {
				continue
			}
			next.Text = item.Text
		case llm.ChatMessageContentPartTypeImage:
			data, ok := dataURL(item.ImageURL)
			if !ok {
				return nil, fmt.Errorf("Gemini requires inline image data")
			}
			next.InlineData = data
		case llm.ChatMessageContentPartTypeAudio:
			if data, ok := dataURL(item.InputAudioData); ok {
				next.InlineData = data
			} else {
				audioType := "audio/" + item.InputAudioFormat
				if item.InputAudioFormat == "mp3" {
					audioType = "audio/mpeg"
				}
				next.InlineData = &inlineData{MIMEType: audioType, Data: item.InputAudioData}
			}
		case llm.ChatMessageContentPartTypeFile:
			if data, ok := dataURL(item.FileDataBase64); ok {
				next.InlineData = data
			} else {
				fileType, _, _ := mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(item.Filename)))
				if fileType == "" {
					fileType = "application/octet-stream"
				}
				next.InlineData = &inlineData{MIMEType: fileType, Data: item.FileDataBase64}
			}
		default:
			return nil, fmt.Errorf("unsupported Gemini content part %q", item.Type)
		}
		parts = append(parts, next)
	}
	return parts, nil
}

func dataURL(value string) (*inlineData, bool) {
	meta, data, found := strings.Cut(value, ",")
	if !found || !strings.HasPrefix(meta, "data:") || !strings.HasSuffix(meta, ";base64") {
		return nil, false
	}
	return &inlineData{MIMEType: strings.TrimSuffix(strings.TrimPrefix(meta, "data:"), ";base64"), Data: data}, true
}

func buildTools(defs []llm.ToolDef) []tool {
	if len(defs) == 0 {
		return nil
	}
	declarations := make([]declaration, 0, len(defs))
	for _, def := range defs {
		declarations = append(declarations, declaration{
			Name: def.Name, Description: def.Description, Parameters: cleanSchema(def.Parameters),
		})
	}
	return []tool{{FunctionDeclarations: declarations}}
}

func cleanSchema(schema map[string]any) map[string]any {
	out := make(map[string]any, len(schema))
	for key, value := range schema {
		switch key {
		case "additionalProperties", "$schema":
			continue
		case "properties":
			if properties, ok := value.(map[string]any); ok {
				cleaned := make(map[string]any, len(properties))
				for name, definition := range properties {
					cleaned[name] = cleanSchemaValue(definition)
				}
				value = cleaned
			}
		case "items", "anyOf", "oneOf", "allOf":
			value = cleanSchemaValue(value)
		}
		out[key] = value
	}
	return out
}

func cleanSchemaValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		return cleanSchema(value)
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = cleanSchemaValue(item)
		}
		return out
	default:
		return value
	}
}
