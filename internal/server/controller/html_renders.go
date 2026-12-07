package controller

import (
	"errors"
	"net/http"
	"os"

	"slimebot/internal/tools"
)

func (h *HTTPController) SetHTMLRenderStore(store *tools.HTMLRenderStore) {
	h.htmlRenders = store
}

func (h *HTTPController) GetSessionHTMLRender(c WebContext) {
	if h.htmlRenders == nil {
		jsonError(c, http.StatusNotFound, "HTML render not found.")
		return
	}
	data, err := h.htmlRenders.Read(c.Param("id"), c.Param("renderId"))
	if errors.Is(err, os.ErrNotExist) {
		jsonError(c, http.StatusNotFound, "HTML render not found.")
		return
	}
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	w := c.Writer()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Only the renderer's sandboxed srcdoc is allowed to execute the saved script.
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; frame-ancestors 'none'")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
