package chat

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	llmsvc "slimebot/internal/services/llm"
)

func writeTestAttachment(t *testing.T, name string, raw []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}
	return path
}

func TestBuildUserMessageContentParts_LargeDocumentFallsBackToMetadata(t *testing.T) {
	raw := []byte(strings.Repeat("abcd", 80*1024))
	path := writeTestAttachment(t, "long.txt", raw)

	parts, fallbacks := buildUserMessageContentParts("", []UploadedAttachment{
		{
			Name:      "long.txt",
			Ext:       "TXT",
			MimeType:  "text/plain",
			Category:  attachmentCategoryDocument,
			SizeBytes: int64(len(raw)),
			Path:      path,
		},
	})
	if len(fallbacks) != 1 {
		t.Fatalf("expected fallback metadata for oversized document, got: %v", fallbacks)
	}
	if len(parts) != 1 || parts[0].Type != llmsvc.ChatMessageContentPartTypeText {
		t.Fatalf("expected fallback text part for oversized document, got %#v", parts)
	}
	if !strings.Contains(parts[0].Text, "long.txt") {
		t.Fatalf("expected fallback text to name attachment, got %q", parts[0].Text)
	}
}

func TestBuildAttachmentContentPart_PDFKeepsInlineFileData(t *testing.T) {
	raw := []byte("%PDF-1.7\ntest")
	path := writeTestAttachment(t, "small.pdf", raw)
	part, err := buildAttachmentContentPart(UploadedAttachment{
		Name:      "small.pdf",
		Ext:       "PDF",
		MimeType:  "application/pdf",
		Category:  attachmentCategoryDocument,
		SizeBytes: int64(len(raw)),
		Path:      path,
	})
	if err != nil {
		t.Fatalf("build PDF part failed: %v", err)
	}
	if part.Type != llmsvc.ChatMessageContentPartTypeFile {
		t.Fatalf("expected file part, got %q", part.Type)
	}
	if expect := base64.StdEncoding.EncodeToString(raw); part.FileDataBase64 != expect {
		t.Fatalf("expected full base64 file data preserved")
	}
}

func TestBuildAttachmentContentPart_NonPDFDocumentsFallBack(t *testing.T) {
	for _, test := range []struct {
		name     string
		ext      string
		mimeType string
	}{
		{name: "archive.zip", ext: "zip", mimeType: "application/zip"},
		{name: "report.docx", ext: "docx", mimeType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{name: "notes.txt", ext: "txt", mimeType: "text/plain"},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw := []byte("not a PDF")
			path := writeTestAttachment(t, test.name, raw)
			_, err := buildAttachmentContentPart(UploadedAttachment{
				Name: test.name, Ext: test.ext, MimeType: test.mimeType,
				Category: attachmentCategoryDocument, SizeBytes: int64(len(raw)), Path: path,
			})
			if err == nil {
				t.Fatalf("expected non-PDF document to use text fallback")
			}
		})
	}
}

func TestBuildAttachmentContentPart_ImageUnchanged(t *testing.T) {
	raw := []byte("image bytes")
	path := writeTestAttachment(t, "pixel.png", raw)
	part, err := buildAttachmentContentPart(UploadedAttachment{
		Name: "pixel.png", Ext: "png", MimeType: "image/png",
		Category: attachmentCategoryImage, SizeBytes: int64(len(raw)), Path: path,
	})
	if err != nil {
		t.Fatalf("build image part failed: %v", err)
	}
	if part.Type != llmsvc.ChatMessageContentPartTypeImage {
		t.Fatalf("expected image part, got %q", part.Type)
	}
	if expect := "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw); part.ImageURL != expect {
		t.Fatalf("unexpected image data URL %q", part.ImageURL)
	}
}

func TestBuildUserMessageContentParts_MixedImageAndDocumentKeepsFallbackText(t *testing.T) {
	imageRaw := []byte("image bytes")
	zipRaw := []byte("zip bytes")
	attachments := []UploadedAttachment{
		{
			Name: "pixel.png", Ext: "png", MimeType: "image/png", Category: attachmentCategoryImage,
			SizeBytes: int64(len(imageRaw)), Path: writeTestAttachment(t, "pixel.png", imageRaw),
		},
		{
			Name: "archive.zip", Ext: "zip", MimeType: "application/zip", Category: attachmentCategoryDocument,
			SizeBytes: int64(len(zipRaw)), Path: writeTestAttachment(t, "archive.zip", zipRaw),
		},
	}

	parts, fallbacks := buildUserMessageContentParts("inspect these", attachments)
	if len(fallbacks) != 1 || !strings.Contains(fallbacks[0], "archive.zip") {
		t.Fatalf("expected ZIP fallback metadata, got %v", fallbacks)
	}
	if len(parts) != 2 {
		t.Fatalf("expected fallback text and image parts, got %#v", parts)
	}
	if parts[0].Type != llmsvc.ChatMessageContentPartTypeText {
		t.Fatalf("expected first part to contain fallback text, got %#v", parts[0])
	}
	for _, expected := range []string{"inspect these", "Uploaded files for this turn:", "archive.zip"} {
		if !strings.Contains(parts[0].Text, expected) {
			t.Fatalf("fallback text %q does not contain %q", parts[0].Text, expected)
		}
	}
	if parts[1].Type != llmsvc.ChatMessageContentPartTypeImage {
		t.Fatalf("expected image part to survive fallback, got %#v", parts[1])
	}
}

func TestClassifyAttachmentCategory_DefaultToDocument(t *testing.T) {
	got := classifyAttachmentCategory("application/x-custom-binary", "bin")
	if got != attachmentCategoryDocument {
		t.Fatalf("expected default category=document, got=%q", got)
	}
}
