package application

import (
	"bytes"
	"image"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
)

// NormalizeThumbWidth snaps requested thumbnail widths to discrete cache buckets so identical
// UI card sizes share the same resized artifact on disk (0 disables resizing).
func NormalizeThumbWidth(w int) int {
	switch {
	case w <= 0:
		return 0
	case w <= 80:
		return 64
	case w <= 200:
		return 160
	case w <= 420:
		return 360
	case w <= 800:
		return 720
	default:
		return 1280
	}
}

// ResizeThumbnail downscales raw image bytes to fit targetWidth using fast area-averaging and encodes
// opaque images as JPEG (~15-35 KB) or transparent images as PNG. When decoding is unsupported
// (e.g. WebP) or already compact at/below targetWidth, it returns raw unchanged with resized=false.
func ResizeThumbnail(raw []byte, contentType string, targetWidth int, quality int) ([]byte, string, bool) {
	if targetWidth <= 0 || len(raw) == 0 {
		return raw, contentType, false
	}

	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return raw, contentType, false
	}

	bounds := src.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return raw, contentType, false
	}
	if srcW <= targetWidth && len(raw) <= 64*1024 {
		return raw, contentType, false
	}

	dstW := targetWidth
	if srcW <= dstW {
		dstW = srcW
	}
	dstH := (srcH * dstW) / srcW
	if dstH < 1 {
		dstH = 1
	}

	var dst *image.NRGBA
	transparent := false
	if _, isYCbCr := src.(*image.YCbCr); isYCbCr {
		// Opaque JPEGs use Go's fast unrolled drawYCbCr -> *image.RGBA path and never contain alpha.
		rgba := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
		draw.Draw(rgba, rgba.Bounds(), src, bounds.Min, draw.Src)
		dst = downscalePix(rgba.Pix, rgba.Stride, srcW, srcH, dstW, dstH)
	} else {
		nrgba := toNRGBA(src)
		dst = downscalePix(nrgba.Pix, nrgba.Stride, srcW, srcH, dstW, dstH)
		transparent = hasAlphaTransparency(dst)
	}

	if transparent {
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&buf, dst); err != nil {
			return raw, contentType, false
		}
		return buf.Bytes(), "image/png", true
	}

	if quality <= 0 || quality > 95 {
		if targetWidth <= 64 {
			quality = 74
		} else {
			quality = 82
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: quality}); err != nil {
		return raw, contentType, false
	}
	return buf.Bytes(), "image/jpeg", true
}

func downscalePix(pix []byte, stride, srcW, srcH, dstW, dstH int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))

	for dy := 0; dy < dstH; dy++ {
		sy0 := (dy * srcH) / dstH
		sy1 := ((dy + 1) * srcH) / dstH
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > srcH {
			sy1 = srcH
		}

		for dx := 0; dx < dstW; dx++ {
			sx0 := (dx * srcW) / dstW
			sx1 := ((dx + 1) * srcW) / dstW
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx1 > srcW {
				sx1 = srcW
			}

			var rSum, gSum, bSum, aSum, count uint64
			for sy := sy0; sy < sy1; sy++ {
				rowOff := sy * stride
				for sx := sx0; sx < sx1; sx++ {
					off := rowOff + sx*4
					rSum += uint64(pix[off])
					gSum += uint64(pix[off+1])
					bSum += uint64(pix[off+2])
					aSum += uint64(pix[off+3])
					count++
				}
			}

			dstOff := dst.PixOffset(dx, dy)
			if count == 0 {
				continue
			}
			dst.Pix[dstOff] = uint8(rSum / count)
			dst.Pix[dstOff+1] = uint8(gSum / count)
			dst.Pix[dstOff+2] = uint8(bSum / count)
			dst.Pix[dstOff+3] = uint8(aSum / count)
		}
	}
	return dst
}

func toNRGBA(src image.Image) *image.NRGBA {
	b := src.Bounds()
	if existing, ok := src.(*image.NRGBA); ok && b.Min.X == 0 && b.Min.Y == 0 {
		return existing
	}
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), src, b.Min, draw.Src)
	return out
}

func hasAlphaTransparency(img *image.NRGBA) bool {
	pix := img.Pix
	for i := 3; i < len(pix); i += 4 {
		if pix[i] < 250 {
			return true
		}
	}
	return false
}
