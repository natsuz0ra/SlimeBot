package chat

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"strings"
	"testing"

	llmsvc "slimebot/internal/services/llm"
)

// noisyPNG builds a large, incompressible PNG whose bytes shrink noticeably when resized.
func noisyPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	noise := rand.New(rand.NewSource(1))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(noise.Intn(256)), G: uint8(noise.Intn(256)), B: uint8(noise.Intn(256)), A: 255})
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		t.Fatalf("encode png failed: %v", err)
	}
	return buffer.Bytes()
}

// tinyPNGBytes builds a valid 2x2 PNG used wherever a test only needs real image bytes.
func tinyPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		t.Fatalf("encode png failed: %v", err)
	}
	return buffer.Bytes()
}

func imageDataURL(mimeType string, raw []byte) string {
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

func TestShrinkImageDataURLBoundsLongestEdgeAndShrinksBytes(t *testing.T) {
	raw := noisyPNG(t, 2400, 1600)
	shrunk, ok := shrinkImageDataURL(imageDataURL("image/png", raw), 1568, 82)
	if !ok {
		t.Fatalf("expected the image to shrink")
	}
	mimeType, data, ok := decodeImageDataURL(shrunk)
	if !ok {
		t.Fatalf("shrunk data URL is not decodable: %q", shrunk[:32])
	}
	if mimeType != "image/jpeg" {
		t.Fatalf("opaque image should be re-encoded as JPEG, got %q", mimeType)
	}
	if len(data) >= len(raw) {
		t.Fatalf("shrunk bytes = %d, original = %d", len(data), len(raw))
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode shrunk image failed: %v", err)
	}
	if bounds := decoded.Bounds(); bounds.Dx() > 1568 || bounds.Dy() > 1568 {
		t.Fatalf("shrunk bounds = %v, want longest edge <= 1568", bounds)
	}
}

func TestShrinkImageDataURLLeavesUndecodableOrTinyImages(t *testing.T) {
	webp := imageDataURL("image/webp", []byte("RIFF____WEBPVP8 not really decodable"))
	if got, ok := shrinkImageDataURL(webp, 768, 65); ok || got != webp {
		t.Fatalf("undecodable image must stay unchanged")
	}
	tiny := imageDataURL("image/png", noisyPNG(t, 4, 4))
	if got, ok := shrinkImageDataURL(tiny, 768, 65); ok || got != tiny {
		t.Fatalf("already tiny image must stay unchanged")
	}
	if _, ok := shrinkImageDataURL("https://example.com/a.png", 768, 65); ok {
		t.Fatalf("remote URL is not an inline image")
	}
}

func TestDegradeImagePartsShrinksThenDropsWithoutMutatingInput(t *testing.T) {
	raw := noisyPNG(t, 2400, 1600)
	original := []llmsvc.ChatMessage{{
		Role: "user", Content: "look at this",
		ContentParts: []llmsvc.ChatMessageContentPart{
			{Type: llmsvc.ChatMessageContentPartTypeText, Text: "look at this"},
			{Type: llmsvc.ChatMessageContentPartTypeImage, ImageURL: imageDataURL("image/png", raw)},
		},
	}}
	before := original[0].ContentParts[1].ImageURL

	shrunk, changed := degradeImageParts(original, 1)
	if !changed {
		t.Fatalf("level 1 should shrink the image")
	}
	if shrunk[0].ContentParts[1].ImageURL == before {
		t.Fatalf("level 1 should replace the data URL")
	}
	if original[0].ContentParts[1].ImageURL != before || len(original[0].ContentParts) != 2 {
		t.Fatalf("input messages must not be mutated")
	}

	dropped, changed := degradeImageParts(original, len(imageShrinkLevels)+1)
	if !changed {
		t.Fatalf("the last level should drop images")
	}
	for _, part := range dropped[0].ContentParts {
		if part.Type == llmsvc.ChatMessageContentPartTypeImage {
			t.Fatalf("expected no image parts left, got %#v", dropped[0].ContentParts)
		}
	}
	if !strings.Contains(dropped[0].ContentParts[len(dropped[0].ContentParts)-1].Text, "Image omitted") {
		t.Fatalf("expected an omission note, got %#v", dropped[0].ContentParts)
	}
	if _, changed := degradeImageParts(original, 0); changed {
		t.Fatalf("level 0 must be a no-op")
	}
	if _, changed := degradeImageParts([]llmsvc.ChatMessage{{Role: "user", Content: "text only"}}, 1); changed {
		t.Fatalf("messages without images must be unchanged")
	}
}
