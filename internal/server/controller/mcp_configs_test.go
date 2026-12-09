package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"slimebot/internal/domain"
	"slimebot/internal/mcp"
	configsvc "slimebot/internal/services/config"
)

type mcpConfigServiceStub struct {
	items []configsvc.MCPConfigView
	tools *configsvc.MCPToolListResponse
}

func (s *mcpConfigServiceStub) List(context.Context) ([]configsvc.MCPConfigView, error) {
	return s.items, nil
}

func (s *mcpConfigServiceStub) ValidateConfig(string) error {
	return nil
}

func (s *mcpConfigServiceStub) Create(context.Context, configsvc.MCPConfigInput) (*domain.MCPConfig, error) {
	return nil, nil
}

func (s *mcpConfigServiceStub) Update(context.Context, string, configsvc.MCPConfigInput) error {
	return nil
}

func (s *mcpConfigServiceStub) Delete(context.Context, string) error {
	return nil
}

func (s *mcpConfigServiceStub) GetTools(context.Context, string) (*configsvc.MCPToolListResponse, error) {
	return s.tools, nil
}

func TestListMCPConfigsExposesRuntimeStatus(t *testing.T) {
	checkedAt := time.Date(2026, 4, 29, 1, 2, 3, 0, time.UTC)
	service := &mcpConfigServiceStub{items: []configsvc.MCPConfigView{
		{
			MCPConfig:     domain.MCPConfig{ID: "failed", Name: "Docs", IsEnabled: true},
			RuntimeStatus: &mcp.ServerStatus{Status: "error", Error: "connection closed", CheckedAt: checkedAt},
		},
		{MCPConfig: domain.MCPConfig{ID: "disabled"}},
	}}
	controller := NewHTTPController(nil, nil, nil, service, nil, nil, nil, nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/mcp-configs", nil)
	resp := httptest.NewRecorder()
	controller.ListMCPConfigs(NewChiContext(resp, req))

	var items []configsvc.MCPConfigView
	err := json.Unmarshal(resp.Body.Bytes(), &items)
	if resp.Code != http.StatusOK || err != nil || len(items) != 2 {
		t.Fatalf("response status=%d body=%s decode error=%v", resp.Code, resp.Body.String(), err)
	}
	if items[0].ID != "failed" || !items[0].IsEnabled || items[0].RuntimeStatus == nil ||
		*items[0].RuntimeStatus != *service.items[0].RuntimeStatus || items[1].RuntimeStatus != nil {
		t.Fatalf("unexpected API response: %s", resp.Body.String())
	}
}

func TestGetMCPConfigToolsReturnsToolList(t *testing.T) {
	controller := NewHTTPController(nil, nil, nil, &mcpConfigServiceStub{tools: &configsvc.MCPToolListResponse{
		ConfigID:  "mcp-1",
		Name:      "github",
		IsEnabled: true,
		Status:    configsvc.MCPToolStatusLoaded,
		ToolCount: 1,
		Tools: []configsvc.MCPToolItem{{
			Name:               "search",
			FunctionName:       "mcp_1__search",
			Description:        "Search repositories",
			ParameterCount:     1,
			RequiredParameters: []string{"query"},
		}},
	}}, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/mcp-configs/mcp-1/tools", nil)
	resp := httptest.NewRecorder()
	controller.GetMCPConfigTools(NewChiContext(resp, req))

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", resp.Code, resp.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body["status"] != string(configsvc.MCPToolStatusLoaded) || body["toolCount"].(float64) != 1 {
		t.Fatalf("unexpected response: %#v", body)
	}
}
