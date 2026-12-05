package controller

import (
	"errors"
	"io"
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
	status, err := h.voice.Status(c.Request().Context())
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
	if !bindJSONOrBadRequest(c, &input, "Invalid voice input settings.") {
		return
	}
	if err := h.voice.UpdateSettings(c.Request().Context(), input); err != nil {
		jsonInternalError(c, err)
		return
	}
	h.GetVoiceStatus(c)
}

func (h *HTTPController) TranscribeVoice(c WebContext) {
	if !h.voiceAvailable(c) {
		return
	}
	req := c.Request()
	req.Body = http.MaxBytesReader(c.Writer(), req.Body, 26<<20)
	if err := req.ParseMultipartForm(1 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeVoiceError(c, voicesvc.ErrAudioTooLarge)
		} else {
			jsonError(c, http.StatusBadRequest, "Expected a multipart audio file.")
		}
		return
	}
	defer req.MultipartForm.RemoveAll()
	file, header, err := req.FormFile("file")
	if err != nil {
		writeVoiceError(c, voicesvc.ErrEmptyAudio)
		return
	}
	defer file.Close()
	if header.Size > voicesvc.MaxAudioBytes {
		writeVoiceError(c, voicesvc.ErrAudioTooLarge)
		return
	}
	audio, err := io.ReadAll(io.LimitReader(file, voicesvc.MaxAudioBytes+1))
	if err != nil {
		jsonError(c, http.StatusBadRequest, "Unable to read the audio file.")
		return
	}
	result, err := h.voice.Transcribe(req.Context(), voicesvc.TranscribeInput{
		Filename: header.Filename, ContentType: header.Header.Get("Content-Type"),
		Audio: audio, Language: req.PostFormValue("language"),
	})
	if err != nil {
		writeVoiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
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
	case errors.Is(err, voicesvc.ErrVoiceNotConfigured):
		status, code = http.StatusBadRequest, "voice_not_configured"
	case errors.Is(err, voicesvc.ErrVoiceDisabled):
		status, code = http.StatusForbidden, "voice_disabled"
	case errors.Is(err, voicesvc.ErrBrowserProviderOnly):
		status, code = http.StatusBadRequest, "voice_browser_only"
	case errors.Is(err, voicesvc.ErrAudioTooLarge):
		status, code = http.StatusRequestEntityTooLarge, "audio_too_large"
	case errors.Is(err, voicesvc.ErrEmptyAudio):
		status, code = http.StatusBadRequest, "voice_empty_audio"
	case errors.Is(err, voicesvc.ErrUpstream):
		status, code = http.StatusBadGateway, "voice_upstream_failed"
	default:
		jsonInternalError(c, err)
		return
	}
	apierrors.WriteJSONError(c.Writer(), status, apierrors.APIError{Code: code, Message: err.Error()})
}
