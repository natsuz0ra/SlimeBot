package controller

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"slimebot/internal/domain"
	chatsvc "slimebot/internal/services/chat"

	"github.com/go-chi/chi/v5"
)

type chatUploadStub struct {
	bytesByHash map[string][]byte
	purged      []string
	swept       []string
}

func (s *chatUploadStub) SaveFiles(string, []*multipart.FileHeader) ([]chatsvc.UploadedAttachment, error) {
	return nil, nil
}

func (s *chatUploadStub) PersistedPath(_, _, _ string) string {
	return ""
}

func (s *chatUploadStub) ReadPersisted(_, contentHash, _ string) ([]byte, error) {
	data, ok := s.bytesByHash[contentHash]
	if !ok {
		return nil, chatsvc.ErrAttachmentUnavailable
	}
	return data, nil
}

func (s *chatUploadStub) CopyRetainedAttachments(context.Context, string, string, []domain.MessageAttachment) error {
	return nil
}

func (s *chatUploadStub) PurgeSession(sessionID string) error {
	s.purged = append(s.purged, sessionID)
	return nil
}

func (s *chatUploadStub) SweepSession(sessionID string, _ []domain.MessageAttachment) error {
	s.swept = append(s.swept, sessionID)
	return nil
}

type attachmentSessionStub struct {
	sessionServiceStub
	attachments []domain.MessageAttachment
}

func (s attachmentSessionStub) FindSessionAttachment(_ context.Context, _, attachmentID string) (*domain.MessageAttachment, error) {
	for _, attachment := range s.attachments {
		if attachment.ID == attachmentID {
			found := attachment
			return &found, nil
		}
	}
	return nil, nil
}

func newAttachmentRouter(sessions sessionService, uploads chatUploadService) chi.Router {
	controller := NewHTTPController(sessions, nil, nil, nil, nil, nil, nil, nil, uploads)
	router := chi.NewRouter()
	router.Get("/sessions/{id}/attachments/{attachmentId}", func(w http.ResponseWriter, r *http.Request) {
		controller.GetSessionAttachment(NewChiContext(w, r))
	})
	return router
}

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		t.Fatalf("encode png failed: %v", err)
	}
	return buffer.Bytes()
}

func TestGetSessionAttachmentStreamsVerifiedBytes(t *testing.T) {
	raw := testPNGBytes(t)
	uploads := &chatUploadStub{bytesByHash: map[string][]byte{"abc123": raw}}
	sessions := attachmentSessionStub{attachments: []domain.MessageAttachment{{
		ID: "att-1", Name: "shot.png", MimeType: "application/octet-stream", ContentHash: "abc123",
	}}}
	router := newAttachmentRouter(sessions, uploads)

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/sessions/s1/attachments/att-1", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", response.Code, response.Body.String())
	}
	if !bytes.Equal(response.Body.Bytes(), raw) {
		t.Fatalf("body does not match the retained bytes")
	}
	if got := response.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("content type = %q, want sniffed image/png", got)
	}
	if got := response.Header().Get("ETag"); got != `"abc123"` {
		t.Fatalf("etag = %q", got)
	}
	if got := response.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("cache control = %q", got)
	}
	if got := response.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("nosniff header = %q", got)
	}

	cached := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/sessions/s1/attachments/att-1", nil)
	request.Header.Set("If-None-Match", `"abc123"`)
	router.ServeHTTP(cached, request)
	if cached.Code != http.StatusNotModified || cached.Body.Len() != 0 {
		t.Fatalf("conditional request status = %d body = %d bytes, want 304 with no body", cached.Code, cached.Body.Len())
	}
}

func TestGetSessionAttachmentAnswersNotFoundForUnknownOrLostFiles(t *testing.T) {
	uploads := &chatUploadStub{bytesByHash: map[string][]byte{}}
	sessions := attachmentSessionStub{attachments: []domain.MessageAttachment{
		{ID: "att-1", Name: "shot.png", ContentHash: "abc123"},
		{ID: "att-2", Name: "legacy.png"},
	}}
	router := newAttachmentRouter(sessions, uploads)

	for _, path := range []string{"/sessions/s1/attachments/att-1", "/sessions/s1/attachments/att-2", "/sessions/s1/attachments/unknown"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404: %s", path, response.Code, response.Body.String())
		}
	}
}
