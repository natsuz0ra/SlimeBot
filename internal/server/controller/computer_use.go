package controller

import (
	"errors"
	"io"
	"net/http"

	"slimebot/internal/services/computer"
)

func (h *HTTPController) ComputerUseStatus(c WebContext) {
	c.JSON(http.StatusOK, h.computer.Status(c.Request().Context(), c.Query("refresh") == "true"))
}

func (h *HTTPController) UpdateComputerUseConfig(c WebContext) {
	config := h.computer.Config()
	if !bindJSONOrBadRequest(c, &config, "Invalid Computer Use configuration.") {
		return
	}
	saved, err := h.computer.UpdateConfig(c.Request().Context(), config)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, saved)
}

func (h *HTTPController) InstallComputerDriver(c WebContext) {
	var options struct {
		Version string `json:"version"`
	}
	if err := c.ShouldBindJSON(&options); err != nil && !errors.Is(err, io.EOF) {
		jsonError(c, http.StatusBadRequest, "Invalid cua-driver installation options.")
		return
	}
	h.startComputerDriver(c, "install", options.Version)
}

func (h *HTTPController) UpdateComputerDriver(c WebContext) {
	h.startComputerDriver(c, "update", "")
}

func (h *HTTPController) startComputerDriver(c WebContext, operation, version string) {
	state, err := h.computer.StartInstall(operation, version)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, computer.ErrBusy) {
			status = http.StatusConflict
		}
		jsonError(c, status, err.Error())
		return
	}
	c.JSON(http.StatusAccepted, state)
}

func (h *HTTPController) CancelComputerDriver(c WebContext) {
	c.JSON(http.StatusAccepted, h.computer.Cancel())
}

func (h *HTTPController) UninstallComputerDriver(c WebContext) {
	if err := h.computer.Uninstall(c.Request().Context()); err != nil {
		jsonError(c, http.StatusConflict, err.Error())
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *HTTPController) DoctorComputerUse(c WebContext) {
	c.JSON(http.StatusOK, h.computer.Doctor(c.Request().Context()))
}
