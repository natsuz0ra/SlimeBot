package controller

import (
	"context"
	"errors"
	"net/http"

	"slimebot/internal/server/apierrors"
	voicesvc "slimebot/internal/services/voice"
)

func (h *HTTPController) SetVoiceService(svc *voicesvc.Service) {
	h.voice = svc
}

func (h *HTTPController) GetVoiceStatus(c WebContext) {
	if !h.voiceAvailable(c) {
		return
	}
	status, err := h.voice.Status(c.Request().Context(), c.Request().URL.Query().Get("project"))
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, status)
}

func (h *HTTPController) UpdateVoiceSettings(c WebContext) {
	if !h.voiceAvailable(c) {
		return
	}
	var input voicesvc.UpdateInput
	c.Request().Body = http.MaxBytesReader(c.Writer(), c.Request().Body, 768<<10)
	if !bindJSONOrBadRequest(c, &input, "Invalid voice input settings.") {
		return
	}
	if err := h.voice.UpdateSettings(c.Request().Context(), input); err != nil {
		jsonInternalError(c, err)
		return
	}
	status, err := h.voice.Status(c.Request().Context(), input.Project)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, status)
}

func (h *HTTPController) FinalizeVoiceText(c WebContext) {
	if !h.voiceAvailable(c) {
		return
	}
	var input struct {
		Revision string `json:"revision"`
		Text     string `json:"text"`
		Draft    string `json:"draft"`
		Project  string `json:"project"`
	}
	c.Request().Body = http.MaxBytesReader(c.Writer(), c.Request().Body, 48<<10)
	if !bindJSONOrBadRequest(c, &input, "Invalid transcription text.") {
		return
	}
	text, err := h.voice.Finalize(c.Request().Context(), input.Revision, input.Text, input.Draft, input.Project)
	if err != nil {
		writeVoiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, map[string]string{"text": text})
}

func (h *HTTPController) voiceAvailable(c WebContext) bool {
	if h.voice == nil {
		jsonError(c, http.StatusServiceUnavailable, "Voice input is unavailable.")
		return false
	}
	return true
}

func writeVoiceError(c WebContext, err error) {
	var status int
	var code string
	switch {
	case errors.Is(err, voicesvc.ErrSettingsChanged):
		status, code = http.StatusConflict, "voice_settings_changed"
	case errors.Is(err, voicesvc.ErrVoiceDisabled):
		status, code = http.StatusForbidden, "voice_disabled"
	case errors.Is(err, context.Canceled):
		return
	default:
		jsonInternalError(c, err)
		return
	}
	apierrors.WriteJSONError(c.Writer(), status, apierrors.APIError{Code: code, Message: err.Error()})
}
