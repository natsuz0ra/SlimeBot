package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	chatsvc "slimebot/internal/services/chat"
)

type uploadSessionAttachmentsResponse struct {
	Items []attachmentUploadItem `json:"items"`
}

type attachmentUploadItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Ext         string `json:"ext"`
	SizeBytes   int64  `json:"sizeBytes"`
	MimeType    string `json:"mimeType"`
	Category    string `json:"category,omitempty"`
	IconType    string `json:"iconType"`
	ContentHash string `json:"contentHash,omitempty"`
	Path        string `json:"path,omitempty"`
}

// UploadSessionAttachments stages chat files and returns temporary attachment IDs for the session.
// This endpoint only stores refs; model inference consumes them via chat requests.
func (h *HTTPController) UploadSessionAttachments(c WebContext) {
	sessionID := strings.TrimSpace(c.Param("id"))
	if sessionID == "" {
		jsonError(c, http.StatusBadRequest, "session id is required.")
		return
	}
	form, err := c.MultipartForm()
	if err != nil {
		jsonError(c, http.StatusBadRequest, "Please upload files using multipart/form-data.")
		return
	}
	files := form.File["files"]
	if len(files) == 0 {
		files = form.File["files[]"]
	}
	// Accept both "files" and "files[]" form field names.
	if len(files) == 0 {
		jsonError(c, http.StatusBadRequest, "At least one file is required (field name: files or files[]).")
		return
	}
	items, saveErr := h.chatUploads.SaveFiles(sessionID, files)
	if saveErr != nil {
		jsonError(c, http.StatusBadRequest, saveErr.Error())
		return
	}
	resp := uploadSessionAttachmentsResponse{
		Items: make([]attachmentUploadItem, 0, len(items)),
	}
	for _, item := range items {
		resp.Items = append(resp.Items, attachmentUploadItem{
			ID:          item.ID,
			Name:        item.Name,
			Ext:         item.Ext,
			SizeBytes:   item.SizeBytes,
			MimeType:    item.MimeType,
			Category:    item.Category,
			IconType:    item.IconType,
			ContentHash: item.ContentHash,
			Path:        h.chatUploads.PersistedPath(sessionID, item.ContentHash, item.Name),
		})
	}
	// Response is metadata plus temp IDs; chat requests consume them via attachmentIds.
	c.JSON(http.StatusOK, resp)
}

// GetSessionAttachment streams one retained attachment of a session.
// The bytes are re-verified against their hash on every read, so a missing or changed file
// answers 404 and the frontend falls back to its placeholder card.
func (h *HTTPController) GetSessionAttachment(c WebContext) {
	sessionID := strings.TrimSpace(c.Param("id"))
	attachmentID := strings.TrimSpace(c.Param("attachmentId"))
	if sessionID == "" || attachmentID == "" {
		jsonError(c, http.StatusBadRequest, "session id and attachment id are required.")
		return
	}
	ctx := c.Request().Context()
	attachment, err := h.sessions.FindSessionAttachment(ctx, sessionID, attachmentID)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	if attachment == nil || strings.TrimSpace(attachment.ContentHash) == "" || h.chatUploads == nil {
		jsonError(c, http.StatusNotFound, "attachment not found.")
		return
	}
	data, err := h.chatUploads.ReadPersisted(sessionID, attachment.ContentHash, attachment.Name)
	if err != nil {
		if errors.Is(err, chatsvc.ErrAttachmentUnavailable) {
			jsonError(c, http.StatusNotFound, "attachment bytes are unavailable.")
			return
		}
		jsonInternalError(c, err)
		return
	}
	w := c.Writer()
	// The hash identifies the content, so a matching ETag means the browser already holds these bytes.
	etag := `"` + strings.ToLower(strings.TrimSpace(attachment.ContentHash)) + `"`
	if match := c.GetHeader("If-None-Match"); match != "" && strings.Contains(match, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	contentType := strings.TrimSpace(strings.Split(attachment.MimeType, ";")[0])
	if sniffed := http.DetectContentType(data); !strings.HasPrefix(sniffed, "application/octet-stream") {
		contentType = sniffed
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
