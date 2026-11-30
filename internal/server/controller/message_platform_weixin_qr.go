package controller

import (
	"errors"
	"net/http"

	"slimebot/internal/platforms/weixin"
)

func (h *HTTPController) StartWeixinQR(c WebContext) {
	c.Writer().Header().Set("Cache-Control", "no-store")
	result, err := weixin.NewQRClient().Start(c.Request().Context())
	if err != nil {
		jsonError(c, http.StatusBadGateway, err.Error())
		return
	}
	c.JSON(http.StatusOK, result)
}

func (h *HTTPController) PollWeixinQR(c WebContext) {
	c.Writer().Header().Set("Cache-Control", "no-store")
	result, err := weixin.NewQRClient().Poll(c.Request().Context(), c.Query("qrcode"), c.Query("baseUrl"))
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, weixin.ErrInvalidQRInput) {
			status = http.StatusBadRequest
		}
		jsonError(c, status, err.Error())
		return
	}
	c.JSON(http.StatusOK, result)
}
