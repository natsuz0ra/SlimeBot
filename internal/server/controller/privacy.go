package controller

import (
	"context"
	"errors"
	"net/http"
	"time"

	privacysvc "slimebot/internal/services/privacy"
)

func (h *HTTPController) GetPrivacy(c WebContext) {
	snapshot, err := h.privacy.Snapshot(c.Request().Context())
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, snapshot)
}

func (h *HTTPController) UpdatePrivacy(c WebContext) {
	input := struct {
		privacysvc.Config
		ModelEnabled       *bool `json:"modelEnabled"`
		MappingPersistence *bool `json:"mappingPersistence"`
		MappingTTLMinutes  *int  `json:"mappingTtlMinutes"`
	}{Config: privacysvc.DefaultConfig()}
	input.ModelMode = "" // legacy clients use modelEnabled alone
	if !bindJSONOrBadRequest(c, &input, "Invalid privacy configuration.") {
		return
	}
	if input.ModelMode == "" {
		if input.ModelEnabled == nil {
			input.ModelMode = privacysvc.ModeSmart
		} else {
			input.Config.ModelEnabled = *input.ModelEnabled
		}
	}
	if input.MappingTTLMinutes != nil {
		input.Config.MappingTTLMinutes = *input.MappingTTLMinutes
	}
	if err := input.Config.Validate(); err != nil {
		jsonError(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.privacy.UpdateWithMappingSettings(c.Request().Context(), input.Config, input.MappingPersistence, input.MappingTTLMinutes); err != nil {
		if errors.Is(err, privacysvc.ErrMappingConfiguration) {
			jsonError(c, http.StatusBadRequest, err.Error())
		} else {
			jsonInternalError(c, err)
		}
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *HTTPController) PreviewPrivacy(c WebContext) {
	var input struct {
		Text   string             `json:"text"`
		Config *privacysvc.Config `json:"config,omitempty"`
	}
	c.Request().Body = http.MaxBytesReader(c.Writer(), c.Request().Body, 2<<20)
	if !bindJSONOrBadRequest(c, &input, "Invalid preview input.") {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), (privacysvc.MaxModelTimeoutSeconds+5)*time.Second)
	defer cancel()
	preview, err := h.privacy.PreviewWithConfig(ctx, input.Text, input.Config)
	if err != nil {
		jsonError(c, http.StatusBadRequest, err.Error())
		return
	}
	c.JSON(http.StatusOK, preview)
}

func (h *HTTPController) ClearPrivacyRecords(c WebContext) {
	h.privacy.ClearRecords()
	c.Status(http.StatusNoContent)
}
func (h *HTTPController) InstallPrivacyModel(c WebContext) {
	c.JSON(http.StatusAccepted, h.privacy.Model().Install())
}
func (h *HTTPController) CancelPrivacyModel(c WebContext) {
	h.privacy.Model().Cancel()
	c.JSON(http.StatusAccepted, h.privacy.Model().Status())
}
func (h *HTTPController) RemovePrivacyModel(c WebContext) {
	config, err := h.privacy.GetConfig(c.Request().Context())
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	config.ModelMode = privacysvc.ModeRules
	config.ModelEnabled = false
	if err = h.privacy.Update(c.Request().Context(), config); err != nil {
		jsonInternalError(c, err)
		return
	}
	if err = h.privacy.Model().Remove(); err != nil {
		jsonError(c, http.StatusConflict, err.Error())
		return
	}
	c.Status(http.StatusNoContent)
}
