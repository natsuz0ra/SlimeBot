package controller

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"slimebot/internal/logging"
	"slimebot/internal/updater"
)

func (h *HTTPController) GetUpdateCheck(c WebContext) {
	force := strings.TrimSpace(c.Request().URL.Query().Get("force")) == "1"
	result, err := h.update.Check(c.Request().Context(), force)
	if err != nil {
		logging.Warn("update_check_failed", "err", err)
		status := http.StatusInternalServerError
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
		}
		jsonError(c, status, "Could not check for SlimeBot updates on GitHub. Try again later.")
		return
	}
	c.JSON(http.StatusOK, result)
}

func (h *HTTPController) GetUpdateJob(c WebContext) {
	status, err := h.update.Status(c.Request().Context())
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, status)
}

func (h *HTTPController) ApplyUpdate(c WebContext) {
	var req updater.ApplyRequest
	if !bindJSONOrBadRequest(c, &req, "Invalid request payload format.") {
		return
	}
	status, err := h.update.Apply(c.Request().Context(), req)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, status)
}
