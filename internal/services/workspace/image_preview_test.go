package workspace

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func writeSyntheticJPEG(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x * 255) / max(1, w)),
				G: uint8((y * 255) / max(1, h)),
				B: uint8(((x ^ y) * 3) & 0xff),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	full := filepath.Join(dir, name)
	if err := os.WriteFile(full, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write jpeg: %v", err)
	}
	return full
}

func TestReadImageFileWithMaxWidthScalesLargeJPEG(t *testing.T) {
	dir := t.TempDir()
	writeSyntheticJPEG(t, dir, "large.jpg", 1600, 1200)

	orig, err := ReadImageFileWithMaxWidth(dir, "large.jpg", 0)
	if err != nil {
		t.Fatalf("read original: %v", err)
	}
	preview, err := ReadImageFileWithMaxWidth(dir, "large.jpg", 400)
	if err != nil {
		t.Fatalf("read preview: %v", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(preview.Data))
	if err != nil {
		t.Fatalf("decode preview config: %v", err)
	}
	if cfg.Width != 400 || cfg.Height != 300 {
		t.Fatalf("preview dimensions = %dx%d, want 400x300", cfg.Width, cfg.Height)
	}
	if len(preview.Data) >= len(orig.Data) {
		t.Fatalf("expected preview (%d bytes) smaller than original (%d bytes)", len(preview.Data), len(orig.Data))
	}
}

func TestReadImageFileWithMaxWidthReturnsOriginalWhenAlreadySmall(t *testing.T) {
	dir := t.TempDir()
	writeSyntheticJPEG(t, dir, "small.jpg", 200, 100)

	orig, err := ReadImageFile(dir, "small.jpg")
	if err != nil {
		t.Fatalf("read original: %v", err)
	}
	preview, err := ReadImageFileWithMaxWidth(dir, "small.jpg", 960)
	if err != nil {
		t.Fatalf("read preview: %v", err)
	}
	if !bytes.Equal(preview.Data, orig.Data) {
		t.Fatalf("expected small image to return original bytes unchanged")
	}
}
