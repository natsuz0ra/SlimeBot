package workspace

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
)

const (
	minPreviewWidth = 64
	maxPreviewWidth = 1920
	previewJPEGQual = 84
)

// ReadImageFileWithMaxWidth reads a raster image and, when maxWidth > 0 and the
// image is a JPEG or PNG wider than maxWidth, returns a proportionally scaled
// preview image to speed up chat rendering and reduce renderer memory usage.
// Unsupported formats (such as animated GIF or WebP), images already within
// maxWidth, or previews that do not shrink the byte size return the original data.
func ReadImageFileWithMaxWidth(directory, targetPath string, maxWidth int) (ImageData, error) {
	img, err := ReadImageFile(directory, targetPath)
	if err != nil || maxWidth <= 0 {
		return img, err
	}
	if img.ContentType != "image/jpeg" && img.ContentType != "image/png" {
		return img, nil
	}
	if maxWidth < minPreviewWidth {
		maxWidth = minPreviewWidth
	} else if maxWidth > maxPreviewWidth {
		maxWidth = maxPreviewWidth
	}

	cfg, format, err := image.DecodeConfig(bytes.NewReader(img.Data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width <= maxWidth {
		return img, nil
	}
	if format != "jpeg" && format != "png" {
		return img, nil
	}

	src, _, err := image.Decode(bytes.NewReader(img.Data))
	if err != nil {
		return img, nil
	}

	dstWidth := maxWidth
	dstHeight := int(math.Round(float64(cfg.Height) * float64(dstWidth) / float64(cfg.Width)))
	if dstHeight < 1 {
		dstHeight = 1
	}

	resized := resizeBilinear(src, dstWidth, dstHeight)
	var buf bytes.Buffer
	switch format {
	case "jpeg":
		err = jpeg.Encode(&buf, resized, &jpeg.Options{Quality: previewJPEGQual})
	case "png":
		err = png.Encode(&buf, resized)
	}
	if err != nil || buf.Len() == 0 || buf.Len() >= len(img.Data) {
		return img, nil
	}
	return ImageData{
		Data:        buf.Bytes(),
		ContentType: img.ContentType,
		Name:        img.Name,
	}, nil
}

func resizeBilinear(src image.Image, dstW, dstH int) *image.NRGBA {
	bounds := src.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0 {
		return dst
	}

	// Convert to NRGBA once when needed for fast direct pixel sampling.
	nrgba, ok := src.(*image.NRGBA)
	if !ok {
		nrgba = image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
		for y := 0; y < srcH; y++ {
			for x := 0; x < srcW; x++ {
				nrgba.Set(x, y, color.NRGBAModel.Convert(src.At(bounds.Min.X+x, bounds.Min.Y+y)))
			}
		}
	}

	xRatio := float64(srcW) / float64(dstW)
	yRatio := float64(srcH) / float64(dstH)
	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*yRatio - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(sy)
		y1 := y0 + 1
		if y1 >= srcH {
			y1 = srcH - 1
		}
		fy := sy - float64(y0)
		wy0 := 1.0 - fy
		row0 := y0 * nrgba.Stride
		row1 := y1 * nrgba.Stride
		dstRow := y * dst.Stride

		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*xRatio - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(sx)
			x1 := x0 + 1
			if x1 >= srcW {
				x1 = srcW - 1
			}
			fx := sx - float64(x0)
			wx0 := 1.0 - fx

			i00 := row0 + x0*4
			i10 := row0 + x1*4
			i01 := row1 + x0*4
			i11 := row1 + x1*4

			w00 := wx0 * wy0
			w10 := fx * wy0
			w01 := wx0 * fy
			w11 := fx * fy

			di := dstRow + x*4
			for c := 0; c < 4; c++ {
				v := float64(nrgba.Pix[i00+c])*w00 +
					float64(nrgba.Pix[i10+c])*w10 +
					float64(nrgba.Pix[i01+c])*w01 +
					float64(nrgba.Pix[i11+c])*w11
				dst.Pix[di+c] = uint8(math.Round(v))
			}
		}
	}
	return dst
}
