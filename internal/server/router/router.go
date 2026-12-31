package router

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"slimebot/internal/auth"
	"slimebot/internal/constants"
	"slimebot/internal/server/controller"
	"slimebot/internal/server/middleware"
	"slimebot/internal/server/ws"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/httprate"
)

// RouterConfig holds optional router-level settings.
type RouterConfig struct {
	// CLIToken authenticates the CLI bridge on loopback.
	CLIToken string
	// Headless, if true, skips SPA static file routes.
	Headless     bool
	Daemon       bool
	DesktopToken string
	DesktopFiles fs.FS
	Host         HostController
}

type HostController interface {
	Heartbeat(http.ResponseWriter, *http.Request)
	Release(http.ResponseWriter, *http.Request)
	RegisterBrowser(http.ResponseWriter, *http.Request)
	UnregisterBrowser(http.ResponseWriter, *http.Request)
	Shutdown(http.ResponseWriter, *http.Request)
	ACP(http.ResponseWriter, *http.Request)
	DesktopAttached() bool
}

// New builds the HTTP router with REST and WebSocket routes.
func New(httpController *controller.HTTPController, wsController *ws.Controller, staticFS fs.FS, rc RouterConfig) http.Handler {
	r := chi.NewRouter()
	r.Use(chimiddleware.Compress(5))

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
	})

	authmw := []func(http.Handler) http.Handler{middleware.RequireLocalToken(rc.CLIToken, rc.DesktopToken)}
	shared := rc.CLIToken != "" && (rc.Daemon || rc.DesktopToken != "")
	if shared {
		authmw = append(authmw, middleware.DaemonCLIWorkspace)
	}
	if rc.Host != nil {
		local := r.With(middleware.RequireLocalToken(rc.CLIToken, rc.DesktopToken))
		local.Post("/api/host/clients", rc.Host.Heartbeat)
		local.Delete("/api/host/clients/{clientId}", rc.Host.Release)
		desktop := r.With(middleware.RequireLocalToken("", rc.DesktopToken))
		desktop.Put("/api/desktop/browser-bridge", rc.Host.RegisterBrowser)
		desktop.Delete("/api/desktop/browser-bridge", rc.Host.UnregisterBrowser)
		desktop.Post("/api/host/shutdown", rc.Host.Shutdown)
		desktop.Post("/api/desktop/folder-access", checkDesktopFolders)
		r.With(middleware.RequireLocalToken(rc.CLIToken, ""), middleware.DaemonCLIWorkspace).Get("/ws/acp", rc.Host.ACP)
	}

	// REST API
	r.Route("/api", func(api chi.Router) {
		api.Use(httprate.LimitByIP(400, time.Minute))
		api.Route("/webhooks/platforms", func(webhooks chi.Router) {
			webhooks.Use(httprate.LimitByIP(120, time.Minute))
			handler := platformWebhookHandler(httpController.ServePlatformWebhook)
			webhooks.Get("/{platform}", handler)
			webhooks.Post("/{platform}", handler)
		})

		api.With(authmw...).Route("/", func(api chi.Router) {
			if shared {
				api.Get("/daemon/status", adapt(httpController.GetDaemonStatus))
			}
			api.Get("/sessions/search", adapt(httpController.SearchChats))
			api.Get("/sessions", adapt(httpController.ListSessions))
			api.Post("/sessions", adapt(httpController.CreateSession))
			api.Post("/working-directory/validate", adapt(httpController.ValidateWorkingDirectory))
			api.Get("/working-directory/browse", adapt(httpController.BrowseWorkingDirectory))
			api.Get("/working-directory/files", adapt(httpController.WorkspaceFiles))
			api.Get("/working-directory/tree", adapt(httpController.WorkspaceTree))
			api.Get("/working-directory/file", adapt(httpController.WorkspaceFile))
			api.Get("/sessions/{id}", adapt(httpController.GetSession))
			api.Post("/sessions/{id}/fork", adapt(httpController.ForkSession))
			api.Patch("/sessions/{id}/name", adapt(httpController.RenameSession))
			api.Patch("/sessions/{id}/pin", adapt(httpController.PinSession))
			api.Patch("/sessions/{id}/archive", adapt(httpController.ArchiveSession))
			api.Get("/sessions/{id}/export", adapt(httpController.ExportSession))
			api.Post("/sessions/{id}/acp/reset", adapt(httpController.ResetACPSession))
			api.Get("/sessions/{id}/workspace/git-status", adapt(httpController.WorkspaceGitStatus))
			api.Get("/sessions/{id}/workspace/git-branches", adapt(httpController.WorkspaceGitBranches))
			api.Post("/sessions/{id}/workspace/git-switch", adapt(httpController.SwitchWorkspaceGitBranch))
			api.Get("/sessions/{id}/workspace/git-diff", adapt(httpController.WorkspaceGitDiff))
			api.Get("/sessions/{id}/workspace/tree", adapt(httpController.WorkspaceTree))
			api.Get("/sessions/{id}/workspace/files", adapt(httpController.WorkspaceFiles))
			api.Get("/sessions/{id}/workspace/file", adapt(httpController.WorkspaceFile))
			api.Get("/sessions/{id}/workspace/image", adapt(httpController.WorkspaceImage))
			api.Delete("/sessions/{id}", adapt(httpController.DeleteSession))
			api.Delete("/sessions/{id}/privacy-mappings", adapt(httpController.DestroySessionPrivacyMappings))
			api.Get("/sessions/{id}/checkpoints", adapt(httpController.ListFileCheckpoints))
			api.Get("/sessions/{id}/checkpoints/summary", adapt(httpController.SessionFileCheckpointSummary))
			api.Get("/sessions/{id}/checkpoints/summary/diff", adapt(httpController.SessionFileCheckpointDiff))
			api.Post("/sessions/{id}/checkpoints/summary/rollback", adapt(httpController.RollbackSessionFileCheckpoint))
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
			api.Get("/agents/{id}/messages", adapt(httpController.GetAgentMessages))
			api.Post("/agents/{id}/actions", adapt(httpController.AgentAction))
			api.Post("/agent-approvals/{id}", adapt(httpController.ApproveCooperative))
			api.Post("/agent-artifacts/{id}/actions", adapt(httpController.CooperativeArtifact))
			api.Get("/sessions/{id}/messages/search", adapt(httpController.SearchSessionContent))
			api.Get("/sessions/{id}/messages", adapt(httpController.ListMessages))
			api.Get("/sessions/{id}/messages/{messageId}/tools/{toolCallId}/output", adapt(httpController.GetToolCallOutput))
			api.Post("/sessions/{id}/messages/{messageId}/rollback", adapt(httpController.RollbackSessionMessage))
			api.Get("/sessions/{id}/history-nav", adapt(httpController.ListHistoryNav))
			api.Post("/sessions/{id}/attachments", adapt(httpController.UploadSessionAttachments))
			api.Get("/sessions/{id}/attachments/{attachmentId}", adapt(httpController.GetSessionAttachment))
			api.Get("/sessions/{id}/html-renders/{renderId}", adapt(httpController.GetSessionHTMLRender))

			api.Get("/settings", adapt(httpController.GetSettings))
			api.Get("/privacy", adapt(httpController.GetPrivacy))
			api.Put("/privacy", adapt(httpController.UpdatePrivacy))
			api.Post("/privacy/preview", adapt(httpController.PreviewPrivacy))
			api.Delete("/privacy/records", adapt(httpController.ClearPrivacyRecords))
			api.Post("/privacy/model/install", adapt(httpController.InstallPrivacyModel))
			api.Post("/privacy/model/cancel", adapt(httpController.CancelPrivacyModel))
			api.Delete("/privacy/model", adapt(httpController.RemovePrivacyModel))
			api.Get("/computer-use/status", adapt(httpController.ComputerUseStatus))
			api.Put("/computer-use/config", adapt(httpController.UpdateComputerUseConfig))
			api.Post("/computer-use/install", adapt(httpController.InstallComputerDriver))
			api.Post("/computer-use/update", adapt(httpController.UpdateComputerDriver))
			api.Post("/computer-use/cancel", adapt(httpController.CancelComputerDriver))
			api.Delete("/computer-use/driver", adapt(httpController.UninstallComputerDriver))
			api.Post("/computer-use/doctor", adapt(httpController.DoctorComputerUse))
			api.Put("/settings", adapt(httpController.UpdateSettings))
			api.Get("/terminal/status", adapt(httpController.GetTerminalStatus))
			api.Put("/terminal/settings", adapt(httpController.UpdateTerminalSettings))
			api.Post("/terminal/sessions", adapt(httpController.CreateTerminal))
			api.Delete("/terminal/sessions/{id}", adapt(httpController.DeleteTerminal))
			api.Get("/voice/status", adapt(httpController.GetVoiceStatus))
			api.Put("/voice/settings", adapt(httpController.UpdateVoiceSettings))
			api.Post("/voice/finalize", adapt(httpController.FinalizeVoiceText))
			api.Post("/settings/proxy/test", adapt(httpController.TestProxyConnection))
			api.Get("/scheduled-tasks", adapt(httpController.ListScheduledTasks))
			api.Get("/scheduled-tasks/delivery-targets", adapt(httpController.ListScheduledTaskDeliveryTargets))
			api.Post("/background-tasks/{id}/actions", adapt(httpController.ActOnBackgroundTask))
			api.Get("/task-center", adapt(httpController.GetTaskCenter))
			api.Get("/usage/summary", adapt(httpController.GetUsageSummary))
			api.Post("/scheduled-tasks", adapt(httpController.CreateScheduledTask))
			api.Patch("/scheduled-tasks/{id}", adapt(httpController.UpdateScheduledTask))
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
			} else if rc.Host != nil {
				api.Post("/update/apply", func(w http.ResponseWriter, r *http.Request) {
					if constants.ClientSurfaceFromContext(r.Context()) != constants.ClientSurfaceCLI || rc.Host.DesktopAttached() {
						http.NotFound(w, r)
						return
					}
					adapt(httpController.ApplyUpdate)(w, r)
				})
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
			api.Get("/message-platform-configs/{id}/recent-chats", adapt(httpController.ListMessagePlatformRecentChats))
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
	// Keep per-turn execution overrides exclusive to authenticated CLI clients.
	if rc.CLIToken != "" {
		r.With(middleware.RequireLocalToken(rc.CLIToken, ""), middleware.DaemonCLIWorkspace).Get("/ws/run", wsController.Run)
	}
	r.With(authmw...).Get("/ws/terminal", wsController.Terminal)
	r.With(authmw...).Get("/ws/chat", func(w http.ResponseWriter, req *http.Request) {
		wsController.Chat(w, req)
	})

	// Explicit daemons serve the renderer only to authenticated Desktop requests.
	if !rc.Headless || rc.Host != nil {
		r.Get("/*", func(w http.ResponseWriter, req *http.Request) {
			desktop := middleware.HasDesktopToken(req, rc.DesktopToken)
			if !auth.IsLocalhost(req) || (rc.Headless && !desktop) {
				http.NotFound(w, req)
				return
			}
			files := staticFS
			if desktop && rc.DesktopFiles != nil {
				if _, err := fs.Stat(rc.DesktopFiles, "index.html"); err == nil {
					files = rc.DesktopFiles
				}
			}
			if files == nil {
				http.NotFound(w, req)
				return
			}
			serveSPA(files)(w, req)
		})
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
