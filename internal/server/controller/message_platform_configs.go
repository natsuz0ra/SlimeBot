package controller

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
	"slimebot/internal/logging"
	"slimebot/internal/platforms"
	configsvc "slimebot/internal/services/config"
)

type messagePlatformConfigRequest struct {
	Platform       string   `json:"platform"`
	DisplayName    string   `json:"displayName"`
	AuthConfigJSON string   `json:"authConfigJson"`
	IsEnabled      bool     `json:"isEnabled"`
	ClearSecrets   []string `json:"clearSecrets"`
}

type platformConnectionResult struct {
	OK        bool   `json:"ok"`
	Message   string `json:"message"`
	LatencyMS int64  `json:"latencyMs"`
}

func (h *HTTPController) ListMessagePlatformCatalog(c WebContext) {
	c.JSON(http.StatusOK, platforms.Catalog())
}

func (h *HTTPController) ListMessagePlatformConfigs(c WebContext) {
	items, err := h.platforms.List(c.Request().Context())
	if err != nil {
		writeMessagePlatformError(c, err)
		return
	}
	statuses := h.platformStatuses()
	result := make([]domain.MessagePlatformConfig, 0, len(items))
	for _, item := range items {
		result = append(result, platformConfigResponse(item, statuses))
	}
	c.JSON(http.StatusOK, result)
}

func (h *HTTPController) ListMessagePlatformRecentChats(c WebContext) {
	ctx := c.Request().Context()
	config, err := h.platforms.Get(ctx, c.Param("id"))
	if err != nil {
		writeMessagePlatformError(c, err)
		return
	}
	if h.platformManager == nil {
		c.JSON(http.StatusOK, []domain.DeliverablePlatformChat{})
		return
	}
	chats, err := h.platformManager.ListRecentChatsForConfig(ctx, config.Platform, config.ID)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, chats)
}

func (h *HTTPController) CreateMessagePlatformConfig(c WebContext) {
	var req messagePlatformConfigRequest
	if !bindJSONOrBadRequest(c, &req, "Invalid request payload format.") {
		return
	}
	if !req.validate(c) {
		return
	}
	ctx := c.Request().Context()
	item, err := h.platforms.Create(ctx, configsvc.MessagePlatformConfigInput{
		Platform: req.Platform, DisplayName: req.DisplayName, AuthConfigJSON: req.AuthConfigJSON, IsEnabled: req.IsEnabled,
	})
	if err != nil {
		writeMessagePlatformError(c, err)
		return
	}
	h.reconcilePlatforms(ctx)
	c.JSON(http.StatusOK, platformConfigResponse(*item, h.platformStatuses()))
}

func (h *HTTPController) UpdateMessagePlatformConfig(c WebContext) {
	var req messagePlatformConfigRequest
	if !bindJSONOrBadRequest(c, &req, "Invalid request payload format.") {
		return
	}
	ctx := c.Request().Context()
	id := c.Param("id")
	h.platformConfigMu.Lock()
	defer h.platformConfigMu.Unlock()
	existing, err := h.platforms.Get(ctx, id)
	if err != nil {
		writeMessagePlatformError(c, err)
		return
	}
	if lowerTrim(req.Platform) != existing.Platform {
		jsonError(c, http.StatusBadRequest, "Platform cannot be changed.")
		return
	}
	req.AuthConfigJSON, err = platforms.MergeAuthConfigSecrets(existing.Platform, existing.AuthConfigJSON, req.AuthConfigJSON, req.ClearSecrets)
	if err != nil {
		jsonError(c, http.StatusBadRequest, err.Error())
		return
	}
	if !req.validate(c) {
		return
	}
	if err := h.platforms.Update(ctx, id, configsvc.MessagePlatformConfigInput{
		Platform: req.Platform, DisplayName: req.DisplayName, AuthConfigJSON: req.AuthConfigJSON,
		IsEnabled: req.IsEnabled,
	}); err != nil {
		writeMessagePlatformError(c, err)
		return
	}
	h.reconcilePlatforms(ctx)
	c.Status(http.StatusNoContent)
}

func (h *HTTPController) DeleteMessagePlatformConfig(c WebContext) {
	ctx := c.Request().Context()
	h.platformConfigMu.Lock()
	defer h.platformConfigMu.Unlock()
	if err := h.platforms.Delete(ctx, c.Param("id")); err != nil {
		writeMessagePlatformError(c, err)
		return
	}
	h.reconcilePlatforms(ctx)
	c.Status(http.StatusNoContent)
}

func (req messagePlatformConfigRequest) validate(c WebContext) bool {
	if !platforms.IsKnownPlatform(req.Platform) {
		jsonError(c, http.StatusBadRequest, "Unknown message platform.")
		return false
	}
	if strings.TrimSpace(req.DisplayName) == "" {
		jsonError(c, http.StatusBadRequest, "displayName is required.")
		return false
	}
	if err := platforms.ValidateAuthConfig(req.Platform, req.AuthConfigJSON); err != nil {
		jsonError(c, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

func (h *HTTPController) TestMessagePlatformConnection(c WebContext) {
	var req struct {
		ID             string `json:"id"`
		Platform       string `json:"platform"`
		AuthConfigJSON string `json:"authConfigJson"`
	}
	if !bindJSONOrBadRequest(c, &req, "Invalid request payload format.") {
		return
	}
	ctx := c.Request().Context()
	platform := lowerTrim(req.Platform)
	raw := strings.TrimSpace(req.AuthConfigJSON)
	if strings.TrimSpace(req.ID) != "" {
		item, err := h.platforms.Get(ctx, strings.TrimSpace(req.ID))
		if err != nil {
			writeMessagePlatformError(c, err)
			return
		}
		if platform != "" && platform != item.Platform {
			jsonError(c, http.StatusBadRequest, "Platform does not match the stored configuration.")
			return
		}
		platform = item.Platform
		if raw == "" {
			raw = item.AuthConfigJSON
		} else {
			raw, err = platforms.MergeAuthConfigSecrets(platform, item.AuthConfigJSON, raw, nil)
			if err != nil {
				jsonError(c, http.StatusBadRequest, err.Error())
				return
			}
		}
	}
	if !platforms.IsKnownPlatform(platform) {
		jsonError(c, http.StatusBadRequest, "Unknown message platform.")
		return
	}
	if err := platforms.ValidateAuthConfig(platform, raw); err != nil {
		jsonError(c, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	start := time.Now()
	err := h.platformManager.TestConnection(ctx, platform, raw)
	result := platformConnectionResult{OK: err == nil, Message: "Connection successful.", LatencyMS: time.Since(start).Milliseconds()}
	if err != nil {
		result.Message = err.Error()
	}
	c.JSON(http.StatusOK, result)
}

func (h *HTTPController) ServePlatformWebhook(platform string, w http.ResponseWriter, r *http.Request) {
	if h.platformManager == nil {
		http.NotFound(w, r)
		return
	}
	h.platformManager.ServeWebhook(platform, w, r)
}

func (h *HTTPController) platformStatuses() map[string]platforms.PlatformStatus {
	return h.platformManager.Statuses()
}

func platformConfigResponse(item domain.MessagePlatformConfig, statuses map[string]platforms.PlatformStatus) domain.MessagePlatformConfig {
	item.AuthConfigJSON, item.ConfiguredSecrets = platforms.SanitizeAuthConfig(item.Platform, item.AuthConfigJSON)
	status, found := statuses[item.Platform]
	if !found || !item.IsEnabled {
		status = platforms.PlatformStatus{Platform: item.Platform, State: platforms.PlatformStopped}
		if !item.IsEnabled {
			status.State = platforms.PlatformDisabled
		}
	}
	item.Status = &status
	return item
}

func (h *HTTPController) reconcilePlatforms(ctx context.Context) {
	// Persistence has completed. A client disconnect must not discard the reload.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := h.platformManager.Reconcile(ctx); err != nil {
		logging.Warn("message_platform_reconcile_failed", "err", err)
	}
}

func writeMessagePlatformError(c WebContext, err error) {
	switch {
	case errors.Is(err, apperrors.ErrNotFound), errors.Is(err, apperrors.ErrConflict), errors.Is(err, context.DeadlineExceeded):
		jsonInternalError(c, err)
	default:
		logging.Warn("message_platform_config_operation_failed")
		jsonError(c, http.StatusInternalServerError, "Message platform configuration operation failed.")
	}
}
