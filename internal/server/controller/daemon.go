package controller

import (
	"net/http"
	"os"

	"slimebot/internal/domain"
	"slimebot/internal/platforms"
	"slimebot/internal/runtime"
	"slimebot/internal/version"
)

func (h *HTTPController) SetDaemonDBPath(path string) {
	h.daemonDBPath = path
}

func (h *HTTPController) GetDaemonStatus(c WebContext) {
	ctx := c.Request().Context()
	configs, err := h.platforms.List(ctx)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	tasks, err := h.schedule.List(ctx, false)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	status := runtime.DaemonStatus{
		Status: "ok", PID: os.Getpid(), Version: version.Info().Version, DBPath: h.daemonDBPath,
	}
	states := h.platformManager.Statuses()
	for _, cfg := range configs {
		if cfg.IsEnabled {
			status.EnabledPlatforms++
			if states[cfg.Platform].State == platforms.PlatformConnected {
				status.ConnectedPlatforms++
			}
		}
	}
	for _, task := range tasks {
		if task.Status == domain.ScheduledTaskStatusScheduled || task.Status == domain.ScheduledTaskStatusRunning {
			status.ActiveScheduledTasks++
		}
	}
	c.JSON(http.StatusOK, status)
}
