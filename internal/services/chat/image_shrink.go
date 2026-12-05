package chat

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"net/http"
	"strings"

	llmsvc "slimebot/internal/services/llm"
)

// imageShrinkLevels are tried in order when a provider rejects the image payload of a request.
// Each level bounds the longest edge and re-encodes, so an already small image still gets smaller bytes.
var imageShrinkLevels = []struct {
	maxDimension int
	quality      int
}{
	{maxDimension: 1568, quality: 82},
	{maxDimension: 768, quality: 65},
}

// imageOmittedNote replaces image parts when shrinking did not satisfy the provider.
const imageOmittedNote = "[Image omitted: the provider rejected image input for this request]"

// degradeImageParts returns a wire copy of messages with every inline image degraded one level further:
// levels 1..len(imageShrinkLevels) shrink and re-encode, the level after the last one drops images to text.
// changed is false when nothing could be degraded, so the caller can move straight to the next level.
func degradeImageParts(messages []llmsvc.ChatMessage, level int) ([]llmsvc.ChatMessage, bool) {
	if level <= 0 || level > len(imageShrinkLevels)+1 {
		return messages, false
	}
	dropImages := level > len(imageShrinkLevels)
	result := messages
	changed := false
	for i, message := range messages {
		if len(message.ContentParts) == 0 {
			continue
		}
		parts := make([]llmsvc.ChatMessageContentPart, 0, len(message.ContentParts)+1)
		messageChanged := false
		dropped := false
		for _, part := range message.ContentParts {
			if part.Type != llmsvc.ChatMessageContentPartTypeImage {
				parts = append(parts, part)
				continue
			}
			if dropImages {
				dropped = true
				continue
			}
			shrunk, ok := shrinkImageDataURL(part.ImageURL, imageShrinkLevels[level-1].maxDimension, imageShrinkLevels[level-1].quality)
			if !ok {
				parts = append(parts, part)
				continue
			}
			part.ImageURL = shrunk
			parts = append(parts, part)
			messageChanged = true
		}
		if dropped {
			parts = append(parts, llmsvc.ChatMessageContentPart{Type: llmsvc.ChatMessageContentPartTypeText, Text: imageOmittedNote})
			messageChanged = true
		}
		if !messageChanged {
			continue
		}
		if !changed {
			result = append([]llmsvc.ChatMessage{}, messages...)
			changed = true
		}
		result[i].ContentParts = parts
	}
	return result, changed
}

// shrinkImageDataURL re-encodes a base64 image data URL at a bounded size.
// ok is false when the image cannot be decoded (webp, malformed bytes) or would not get smaller.
func shrinkImageDataURL(dataURL string, maxDimension, quality int) (string, bool) {
	mimeType, raw, ok := decodeImageDataURL(dataURL)
	if !ok {
		return dataURL, false
	}
	source, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return dataURL, false
	}
	resized := resizeToFit(source, maxDimension)
	var buffer bytes.Buffer
	// Alpha survives only in PNG; opaque images become JPEG, which is far smaller for photos and screenshots.
	if opaqueImage(resized) {
		err = jpeg.Encode(&buffer, resized, &jpeg.Options{Quality: quality})
		mimeType = "image/jpeg"
	} else {
		err = png.Encode(&buffer, resized)
		mimeType = "image/png"
	}
	if err != nil || buffer.Len() >= len(raw) {
		return dataURL, false
	}
	return fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(buffer.Bytes())), true
}

// decodeImageDataURL splits a data URL into its mime type and decoded bytes.
// The sniffed type wins over the declared one so the wire never claims a format the bytes do not have.
func decodeImageDataURL(dataURL string) (string, []byte, bool) {
	header, payload, found := strings.Cut(strings.TrimSpace(dataURL), ",")
	if !found || !strings.HasPrefix(header, "data:") || !strings.Contains(header, ";base64") {
		return "", nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(payload))
	if err != nil || len(raw) == 0 {
		return "", nil, false
	}
	mimeType := normalizeImageMime(strings.TrimPrefix(strings.Split(header, ";")[0], "data:"))
	if sniffed := normalizeImageMime(http.DetectContentType(raw)); sniffed != "application/octet-stream" && sniffed != "" {
		mimeType = sniffed
	}
	if !isInlineImageMime(mimeType) {
		return "", nil, false
	}
	return mimeType, raw, true
}

// opaqueImage reports whether every pixel is fully opaque; unknown types are treated as opaque.
func opaqueImage(img image.Image) bool {
	opaque, ok := img.(interface{ Opaque() bool })
	return !ok || opaque.Opaque()
}

// resizeToFit scales an image down so its longest edge is at most maxDimension, keeping the aspect ratio.
func resizeToFit(source image.Image, maxDimension int) image.Image {
	bounds := source.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	longest := max(width, height)
	if maxDimension <= 0 || longest <= maxDimension {
		return source
	}
	scale := float64(maxDimension) / float64(longest)
	targetWidth := max(1, int(math.Round(float64(width)*scale)))
	targetHeight := max(1, int(math.Round(float64(height)*scale)))
	target := image.NewRGBA(image.Rect(0, 0, targetWidth, targetHeight))
	xRatio := float64(width) / float64(targetWidth)
	yRatio := float64(height) / float64(targetHeight)
	for y := 0; y < targetHeight; y++ {
		sourceY := (float64(y)+0.5)*yRatio - 0.5
		y0, y1, yWeight := bilinearNeighbors(sourceY, height)
		for x := 0; x < targetWidth; x++ {
			sourceX := (float64(x)+0.5)*xRatio - 0.5
			x0, x1, xWeight := bilinearNeighbors(sourceX, width)
			top := blendColor(source.At(bounds.Min.X+x0, bounds.Min.Y+y0), source.At(bounds.Min.X+x1, bounds.Min.Y+y0), xWeight)
			bottom := blendColor(source.At(bounds.Min.X+x0, bounds.Min.Y+y1), source.At(bounds.Min.X+x1, bounds.Min.Y+y1), xWeight)
			target.Set(x, y, blendColor(top, bottom, yWeight))
		}
	}
	return target
}

// bilinearNeighbors clamps a source coordinate to the image and returns its two neighbors plus the weight of the second.
func bilinearNeighbors(position float64, size int) (int, int, float64) {
	low := int(math.Floor(position))
	weight := position - float64(low)
	if low < 0 {
		return 0, 0, 0
	}
	if low >= size-1 {
		return size - 1, size - 1, 0
	}
	return low, low + 1, weight
}

func blendColor(a, b color.Color, weight float64) color.RGBA {
	first := color.RGBAModel.Convert(a).(color.RGBA)
	second := color.RGBAModel.Convert(b).(color.RGBA)
	blend := func(x, y uint8) uint8 { return uint8(float64(x)*(1-weight) + float64(y)*weight + 0.5) }
	return color.RGBA{R: blend(first.R, second.R), G: blend(first.G, second.G), B: blend(first.B, second.B), A: blend(first.A, second.A)}
}
