package router

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"slimebot/internal/auth"
	"slimebot/internal/config"
	"slimebot/internal/server/controller"
	"slimebot/internal/server/middleware"
	"slimebot/internal/server/ws"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/go-chi/httprate"
)

// RouterConfig holds optional router-level settings.
type RouterConfig struct {
	// CLIToken, if set, enables localhost CLI token bypass auth.
	CLIToken string
	// Headless, if true, skips SPA static file routes.
	Headless bool
	// DesktopToken authenticates only the desktop-owned loopback server.
	DesktopToken string
}

// New builds the HTTP router with REST and WebSocket routes.
func New(cfg config.Config, tokenManager *auth.TokenManager, httpController *controller.HTTPController, wsController *ws.Controller, staticFS fs.FS, routerCfg ...RouterConfig) http.Handler {
	var rc RouterConfig
	if len(routerCfg) > 0 {
		rc = routerCfg[0]
	}
	r := chi.NewRouter()
	if strings.TrimSpace(cfg.Frontend) != "" {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins:   []string{cfg.Frontend},
			AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
			AllowedHeaders:   []string{"Content-Type", "Authorization"},
			ExposedHeaders:   []string{"Content-Disposition"},
			AllowCredentials: true,
		}))
	}
	r.Use(chimiddleware.Compress(5))

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
	})

	// REST API
	r.Route("/api", func(api chi.Router) {
		api.Use(httprate.LimitByIP(400, time.Minute))
		if rc.DesktopToken == "" {
			api.With(httprate.LimitByIP(30, time.Minute)).Post("/login", adapt(httpController.Login))
		}
		api.Route("/webhooks/platforms", func(webhooks chi.Router) {
			webhooks.Use(httprate.LimitByIP(120, time.Minute))
			handler := platformWebhookHandler(httpController.ServePlatformWebhook)
			webhooks.Get("/{platform}", handler)
			webhooks.Post("/{platform}", handler)
		})

		authmw := middleware.RequireJWT(tokenManager, rc.CLIToken, rc.DesktopToken)
		api.With(authmw).Route("/", func(api chi.Router) {
			if rc.DesktopToken == "" {
				api.Put("/account", adapt(httpController.UpdateAccount))
			}

			api.Get("/sessions/search", adapt(httpController.SearchChats))
			api.Get("/sessions", adapt(httpController.ListSessions))
			api.Post("/sessions", adapt(httpController.CreateSession))
			api.Post("/working-directory/validate", adapt(httpController.ValidateWorkingDirectory))
			api.Get("/working-directory/browse", adapt(httpController.BrowseWorkingDirectory))
			api.Get("/sessions/{id}", adapt(httpController.GetSession))
			api.Patch("/sessions/{id}/name", adapt(httpController.RenameSession))
			api.Patch("/sessions/{id}/pin", adapt(httpController.PinSession))
			api.Get("/sessions/{id}/export", adapt(httpController.ExportSession))
			api.Post("/sessions/{id}/acp/reset", adapt(httpController.ResetACPSession))
			api.Get("/sessions/{id}/workspace/git-status", adapt(httpController.WorkspaceGitStatus))
			api.Get("/sessions/{id}/workspace/git-diff", adapt(httpController.WorkspaceGitDiff))
			api.Get("/sessions/{id}/workspace/tree", adapt(httpController.WorkspaceTree))
			api.Get("/sessions/{id}/workspace/file", adapt(httpController.WorkspaceFile))
			api.Delete("/sessions/{id}", adapt(httpController.DeleteSession))
			api.Delete("/sessions/{id}/privacy-mappings", adapt(httpController.DestroySessionPrivacyMappings))
			api.Get("/sessions/{id}/checkpoints", adapt(httpController.ListFileCheckpoints))
			api.Get("/sessions/{id}/checkpoints/{checkpointId}", adapt(httpController.GetFileCheckpoint))
			api.Get("/sessions/{id}/checkpoints/{checkpointId}/diff", adapt(httpController.DiffFileCheckpoint))
			api.Post("/sessions/{id}/checkpoints/{checkpointId}/rollback", adapt(httpController.RollbackFileCheckpoint))
			api.Get("/sessions/{id}/context-usage", adapt(httpController.GetContextUsage))
			api.Post("/sessions/{id}/context/compact", adapt(httpController.CompactContext))
			api.Get("/sessions/{id}/cooperative", adapt(httpController.ListCooperative))
			api.Get("/sessions/{id}/background-tasks", adapt(httpController.ListBackgroundTasks))
			api.Post("/sessions/{id}/cooperative/stop", adapt(httpController.StopCooperative))
			api.Post("/sessions/{id}/cooperative/tasks", adapt(httpController.CooperativeTask))
			api.Get("/agents/{id}/turns", adapt(httpController.GetAgentTurns))
			api.Post("/agents/{id}/actions", adapt(httpController.AgentAction))
			api.Post("/agent-approvals/{id}", adapt(httpController.ApproveCooperative))
			api.Post("/agent-artifacts/{id}/actions", adapt(httpController.CooperativeArtifact))
			api.Get("/sessions/{id}/messages", adapt(httpController.ListMessages))
			api.Post("/sessions/{id}/attachments", adapt(httpController.UploadSessionAttachments))

			api.Get("/settings", adapt(httpController.GetSettings))
			api.Get("/privacy", adapt(httpController.GetPrivacy))
			api.Put("/privacy", adapt(httpController.UpdatePrivacy))
			api.Post("/privacy/preview", adapt(httpController.PreviewPrivacy))
			api.Delete("/privacy/records", adapt(httpController.ClearPrivacyRecords))
			api.Post("/privacy/model/install", adapt(httpController.InstallPrivacyModel))
			api.Post("/privacy/model/cancel", adapt(httpController.CancelPrivacyModel))
			api.Delete("/privacy/model", adapt(httpController.RemovePrivacyModel))
			api.Put("/settings", adapt(httpController.UpdateSettings))
			api.Get("/terminal/status", adapt(httpController.GetTerminalStatus))
			api.Put("/terminal/settings", adapt(httpController.UpdateTerminalSettings))
			api.Post("/terminal/sessions", adapt(httpController.CreateTerminal))
			api.Delete("/terminal/sessions/{id}", adapt(httpController.DeleteTerminal))
			api.Post("/settings/proxy/test", adapt(httpController.TestProxyConnection))
			api.Get("/scheduled-tasks", adapt(httpController.ListScheduledTasks))
			api.Post("/background-tasks/{id}/actions", adapt(httpController.ActOnBackgroundTask))
			api.Get("/task-center", adapt(httpController.GetTaskCenter))
			api.Get("/usage/summary", adapt(httpController.GetUsageSummary))
			api.Post("/scheduled-tasks", adapt(httpController.CreateScheduledTask))
			api.Patch("/scheduled-tasks/{id}", adapt(httpController.UpdateScheduledTaskModel))
			api.Post("/scheduled-tasks/{id}/actions", adapt(httpController.ActOnScheduledTask))
			api.Get("/scheduled-task-runs", adapt(httpController.ListScheduledTaskRuns))
			api.Get("/scheduled-task-runs/{id}", adapt(httpController.GetScheduledTaskRun))
			api.Get("/scheduled-task-runs/{id}/history", adapt(httpController.GetScheduledTaskRunHistory))
			api.Get("/memory", adapt(httpController.GetMemory))
			api.Delete("/memory/{target}", adapt(httpController.ClearMemory))
			api.Delete("/memory/{target}/entries/{index}", adapt(httpController.DeleteMemoryEntry))
			api.Get("/update/check", adapt(httpController.GetUpdateCheck))
			api.Get("/update/job", adapt(httpController.GetUpdateJob))
			if rc.DesktopToken == "" {
				api.Post("/update/apply", adapt(httpController.ApplyUpdate))
			}
			api.Get("/agents-instructions", adapt(httpController.GetAgentsInstructions))
			api.Put("/agents-instructions", adapt(httpController.UpdateAgentsInstructions))

			api.Get("/llm-configs", adapt(httpController.ListLLMConfigs))
			api.Post("/llm-configs", adapt(httpController.CreateLLMConfig))
			api.Put("/llm-configs/{id}", adapt(httpController.UpdateLLMConfig))
			api.Delete("/llm-configs/{id}", adapt(httpController.DeleteLLMConfig))
			api.Get("/llm-providers", adapt(httpController.ListLLMProviders))
			api.Get("/llm-providers/presets", adapt(httpController.ListLLMProviderPresets))
			api.Post("/llm-providers", adapt(httpController.CreateLLMProvider))
			api.Put("/llm-providers/{id}", adapt(httpController.UpdateLLMProvider))
			api.Delete("/llm-providers/{id}", adapt(httpController.DeleteLLMProvider))
			api.Post("/llm-providers/{id}/discover", adapt(httpController.DiscoverLLMProviderModels))

			api.Get("/mcp-configs", adapt(httpController.ListMCPConfigs))
			api.Post("/mcp-configs", adapt(httpController.CreateMCPConfig))
			api.Get("/mcp-configs/{id}/tools", adapt(httpController.GetMCPConfigTools))
			api.Put("/mcp-configs/{id}", adapt(httpController.UpdateMCPConfig))
			api.Delete("/mcp-configs/{id}", adapt(httpController.DeleteMCPConfig))
			api.Get("/acp-configs", adapt(httpController.ListACPConfigs))
			api.Post("/acp-configs", adapt(httpController.CreateACPConfig))
			api.Put("/acp-configs/{id}", adapt(httpController.UpdateACPConfig))
			api.Delete("/acp-configs/{id}", adapt(httpController.DeleteACPConfig))
			api.Post("/acp-configs/{id}/test", adapt(httpController.TestACPConnection))

			api.Get("/message-platform-configs", adapt(httpController.ListMessagePlatformConfigs))
			api.Get("/message-platform-configs/catalog", adapt(httpController.ListMessagePlatformCatalog))
			api.Post("/message-platform-configs", adapt(httpController.CreateMessagePlatformConfig))
			api.Post("/message-platform-configs/test", adapt(httpController.TestMessagePlatformConnection))
			api.Post("/message-platform-configs/weixin/qr-start", adapt(httpController.StartWeixinQR))
			api.Get("/message-platform-configs/weixin/qr-poll", adapt(httpController.PollWeixinQR))
			api.Put("/message-platform-configs/{id}", adapt(httpController.UpdateMessagePlatformConfig))
			api.Delete("/message-platform-configs/{id}", adapt(httpController.DeleteMessagePlatformConfig))

			api.Get("/skills", adapt(httpController.ListSkills))
			api.Post("/skills/upload", adapt(httpController.UploadSkills))
			api.Patch("/skills/{id}/enabled", adapt(httpController.SetSkillEnabled))
			api.Delete("/skills/{id}", adapt(httpController.DeleteSkill))

			api.Get("/plans", adapt(httpController.ListPlans))
			api.Get("/plans/{id}", adapt(httpController.GetPlan))
			api.Patch("/plans/{id}/status", adapt(httpController.UpdatePlanStatus))
			api.Delete("/plans/{id}", adapt(httpController.DeletePlan))
		})
	})

	// WebSocket
	wsAuthmw := middleware.RequireJWT(tokenManager, rc.CLIToken, rc.DesktopToken)
	r.With(wsAuthmw).Get("/ws/terminal", wsController.Terminal)
	r.With(wsAuthmw).Get("/ws/chat", func(w http.ResponseWriter, req *http.Request) {
		wsController.Chat(w, req)
	})

	// SPA static files (skipped in headless mode)
	if !rc.Headless {
		r.Get("/*", serveSPA(staticFS))
	}

	return r
}

func platformWebhookHandler(serve func(string, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	const bodyLimit = 4 << 20
	return func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > bodyLimit {
			http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
		serve(chi.URLParam(r, "platform"), w, r)
	}
}

func serveSPA(staticFS fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(staticFS, p); err != nil {
			p = "index.html"
		}
		http.ServeFileFS(w, r, staticFS, p)
	}
}

// adapt bridges WebContext-style handlers to net/http.
func adapt(fn func(controller.WebContext)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fn(controller.NewChiContext(w, r))
	}
}
