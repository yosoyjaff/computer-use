package core

import (
	"image"
	"math"
)

// ScaleImage resizes with a box filter (downscale) or nearest neighbour (upscale).
func ScaleImage(src image.Image, scale float64) image.Image {
	if scale <= 0 || math.Abs(scale-1) < 0.01 {
		return src
	}
	b := src.Bounds()
	w := max(1, int(math.Round(float64(b.Dx())*scale)))
	h := max(1, int(math.Round(float64(b.Dy())*scale)))
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	fx := float64(b.Dx()) / float64(w)
	fy := float64(b.Dy()) / float64(h)
	for y := 0; y < h; y++ {
		y0 := b.Min.Y + int(float64(y)*fy)
		y1 := max(y0+1, b.Min.Y+int(float64(y+1)*fy))
		for x := 0; x < w; x++ {
			x0 := b.Min.X + int(float64(x)*fx)
			x1 := max(x0+1, b.Min.X+int(float64(x+1)*fx))
			var r, g, bl, a, n uint32
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := src.At(sx, sy).RGBA()
					r, g, bl, a, n = r+cr, g+cg, bl+cb, a+ca, n+1
				}
			}
			i := dst.PixOffset(x, y)
			if a == 0 {
				continue
			}
			// Un-premultiply the averaged colour.
			dst.Pix[i] = uint8(r * 255 / a)
			dst.Pix[i+1] = uint8(g * 255 / a)
			dst.Pix[i+2] = uint8(bl * 255 / a)
			dst.Pix[i+3] = uint8(a / n >> 8)
		}
	}
	return dst
}

// EffectiveScale keeps screenshots legible: a requested downscale never goes
// below minWidth pixels wide (or the original width, if smaller).
func EffectiveScale(width int, requested float64, minWidth int) float64 {
	if requested <= 0 {
		requested = 1
	}
	if requested >= 1 || width == 0 {
		return requested
	}
	floor := math.Min(1, float64(minWidth)/float64(width))
	return math.Max(requested, floor)
}
