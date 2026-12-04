package core

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
)

// ArrowPolygon is the pointer outline in a 0..27 x 0..40 box, tip at (0,0).
// The same shape is used by the logo and every desktop overlay.
var ArrowPolygon = []Point{{0, 0}, {0, 34}, {9, 26}, {15, 40}, {21, 37}, {15, 24}, {27, 24}}

// AnnotateCapture draws recent interaction marks onto a window capture when the
// cursor mode renders on screenshots. It returns the capture unchanged otherwise.
func AnnotateCapture(c *Capture, cfg CursorConfig, marks []CursorMark) *Capture {
	c.Metadata.VirtualCursorApplied = false
	c.Metadata.VirtualCursorMarkCount = 0
	if !cfg.Mode.RendersOnScreenshot() || len(marks) == 0 {
		return c
	}
	m := c.Metadata
	if m.ContentRect.Empty() || m.PixelWidth == 0 || m.PixelHeight == 0 {
		return c
	}
	sx := float64(m.PixelWidth) / m.ContentRect.Width
	sy := float64(m.PixelHeight) / m.ContentRect.Height
	var projected []Point
	for _, mk := range marks {
		x := (mk.Point.X - m.ContentRect.X) * sx
		y := (mk.Point.Y - m.ContentRect.Y) * sy
		if x < -32 || y < -32 || x > float64(m.PixelWidth)+32 || y > float64(m.PixelHeight)+32 {
			continue
		}
		projected = append(projected, Point{x, y})
	}
	if len(projected) == 0 {
		return c
	}
	src, err := png.Decode(bytes.NewReader(c.PNG))
	if err != nil {
		return c
	}
	canvas := image.NewRGBA(src.Bounds())
	draw.Draw(canvas, canvas.Bounds(), src, src.Bounds().Min, draw.Src)

	scale := math.Max(0.6, sx)
	if cfg.ShowTrail {
		for i := 0; i < len(projected)-1; i++ {
			alpha := uint8(60 + 120*float64(i+1)/float64(len(projected)))
			fillCircle(canvas, projected[i], 4*scale, color.RGBA{56, 189, 248, alpha})
		}
	}
	last := projected[len(projected)-1]
	switch cfg.Style {
	case StyleCrosshair:
		drawCrosshair(canvas, last, 14*scale, color.RGBA{248, 113, 113, 235})
	case StyleSecondCursor:
		drawArrow(canvas, last, scale, color.RGBA{56, 189, 248, 255}, color.RGBA{11, 17, 32, 255})
	default:
		drawArrow(canvas, last, scale, color.RGBA{255, 255, 255, 215}, color.RGBA{15, 23, 42, 230})
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		return c
	}
	c.PNG = buf.Bytes()
	c.Metadata.VirtualCursorApplied = true
	c.Metadata.VirtualCursorMarkCount = len(projected)
	return c
}

func drawArrow(img *image.RGBA, tip Point, scale float64, fill, stroke color.RGBA) {
	poly := make([]Point, len(ArrowPolygon))
	for i, p := range ArrowPolygon {
		poly[i] = Point{tip.X + p.X*0.75*scale, tip.Y + p.Y*0.75*scale}
	}
	// Stroke: fill a slightly grown polygon first.
	grown := make([]Point, len(poly))
	cx, cy := centroid(poly)
	for i, p := range poly {
		dx, dy := p.X-cx, p.Y-cy
		l := math.Hypot(dx, dy)
		if l == 0 {
			grown[i] = p
			continue
		}
		g := 1.6 * scale
		grown[i] = Point{p.X + dx/l*g, p.Y + dy/l*g}
	}
	fillPolygon(img, grown, stroke)
	fillPolygon(img, poly, fill)
}

func drawCrosshair(img *image.RGBA, c Point, r float64, col color.RGBA) {
	for t := -r; t <= r; t++ {
		for w := -1.0; w <= 1; w++ {
			blend(img, int(c.X+t), int(c.Y+w), col)
			blend(img, int(c.X+w), int(c.Y+t), col)
		}
	}
	for a := 0.0; a < 2*math.Pi; a += 0.02 {
		blend(img, int(c.X+r*0.7*math.Cos(a)), int(c.Y+r*0.7*math.Sin(a)), col)
	}
}

func centroid(poly []Point) (float64, float64) {
	var x, y float64
	for _, p := range poly {
		x += p.X
		y += p.Y
	}
	n := float64(len(poly))
	return x / n, y / n
}

// fillPolygon is an even-odd scanline fill with per-pixel alpha blending.
func fillPolygon(img *image.RGBA, poly []Point, col color.RGBA) {
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, p := range poly {
		minY = math.Min(minY, p.Y)
		maxY = math.Max(maxY, p.Y)
	}
	b := img.Bounds()
	for y := int(math.Floor(minY)); y <= int(math.Ceil(maxY)); y++ {
		if y < b.Min.Y || y >= b.Max.Y {
			continue
		}
		fy := float64(y) + 0.5
		var xs []float64
		for i := range poly {
			a, c := poly[i], poly[(i+1)%len(poly)]
			if (a.Y <= fy && c.Y > fy) || (c.Y <= fy && a.Y > fy) {
				xs = append(xs, a.X+(fy-a.Y)/(c.Y-a.Y)*(c.X-a.X))
			}
		}
		sortFloats(xs)
		for i := 0; i+1 < len(xs); i += 2 {
			for x := int(math.Ceil(xs[i] - 0.5)); x <= int(math.Floor(xs[i+1]-0.5)); x++ {
				blend(img, x, y, col)
			}
		}
	}
}

func fillCircle(img *image.RGBA, c Point, r float64, col color.RGBA) {
	for y := int(c.Y - r); y <= int(c.Y+r); y++ {
		for x := int(c.X - r); x <= int(c.X+r); x++ {
			if math.Hypot(float64(x)-c.X, float64(y)-c.Y) <= r {
				blend(img, x, y, col)
			}
		}
	}
}

func blend(img *image.RGBA, x, y int, c color.RGBA) {
	if !(image.Point{x, y}.In(img.Bounds())) {
		return
	}
	i := img.PixOffset(x, y)
	a := float64(c.A) / 255
	for k, v := range []uint8{c.R, c.G, c.B} {
		img.Pix[i+k] = uint8(float64(v)*a + float64(img.Pix[i+k])*(1-a))
	}
	img.Pix[i+3] = uint8(math.Min(255, float64(c.A)+float64(img.Pix[i+3])*(1-a)))
}

func sortFloats(xs []float64) {
	for i := 1; i < len(xs); i++ {
		for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
			xs[j], xs[j-1] = xs[j-1], xs[j]
		}
	}
}

// ArrowImage renders the overlay arrow as a premultiplied RGBA image of the
// given scale, used by desktop overlays.
func ArrowImage(scale float64, ghost bool) *image.RGBA {
	w, h := int(30*scale), int(42*scale)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fill := color.RGBA{56, 189, 248, 255}
	if ghost {
		fill = color.RGBA{255, 255, 255, 230}
	}
	drawArrow(img, Point{2 * scale, 2 * scale}, scale/0.75, fill, color.RGBA{15, 23, 42, 240})
	return img
}
