package iconset

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"github.com/disintegration/imaging"
)

// insideFunc reports whether the point (x, y), in pixels from the top-left
// corner of the canvas, is inside a shape.
type insideFunc func(x, y float64) bool

// coverageMask rasterizes a shape with 4x4 supersampling on its edges.
func coverageMask(size int, inside insideFunc) *image.Alpha {
	m := image.NewAlpha(image.Rect(0, 0, size, size))
	const n = 4
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			x, y := float64(px), float64(py)
			c0, c1, c2, c3 := inside(x, y), inside(x+1, y), inside(x, y+1), inside(x+1, y+1)
			if c0 && c1 && c2 && c3 {
				m.Pix[py*m.Stride+px] = 255
				continue
			}
			if !c0 && !c1 && !c2 && !c3 && !inside(x+0.5, y+0.5) {
				continue
			}
			hits := 0
			for sy := 0; sy < n; sy++ {
				for sx := 0; sx < n; sx++ {
					if inside(x+(float64(sx)+0.5)/n, y+(float64(sy)+0.5)/n) {
						hits++
					}
				}
			}
			m.Pix[py*m.Stride+px] = uint8((hits*255 + n*n/2) / (n * n))
		}
	}
	return m
}

// squircle is a superellipse (|x|^5 + |y|^5 <= 1) filling the square at
// (x0, y0) of side s: the continuous-corner shape of macOS app icons.
func squircle(x0, y0, s float64) insideFunc {
	r := s / 2
	cx, cy := x0+r, y0+r
	return func(x, y float64) bool {
		dx, dy := math.Abs(x-cx)/r, math.Abs(y-cy)/r
		if dx > 1 || dy > 1 {
			return false
		}
		return math.Pow(dx, 5)+math.Pow(dy, 5) <= 1
	}
}

// roundedSquare is the square at (x0, y0) of side s with corner radius rad.
func roundedSquare(x0, y0, s, rad float64) insideFunc {
	return func(x, y float64) bool {
		if x < x0 || y < y0 || x > x0+s || y > y0+s {
			return false
		}
		dx := math.Max(math.Max(x0+rad-x, x-(x0+s-rad)), 0)
		dy := math.Max(math.Max(y0+rad-y, y-(y0+s-rad)), 0)
		return dx*dx+dy*dy <= rad*rad
	}
}

// circle is the circle inscribed in the square at (x0, y0) of side s.
func circle(x0, y0, s float64) insideFunc {
	r := s / 2
	cx, cy := x0+r, y0+r
	return func(x, y float64) bool {
		dx, dy := x-cx, y-cy
		return dx*dx+dy*dy <= r*r
	}
}

// applyMask multiplies img's alpha by mask (same size).
func applyMask(img *image.NRGBA, mask *image.Alpha) *image.NRGBA {
	out := imaging.Clone(img)
	for i := 0; i < len(mask.Pix); i++ {
		a := uint16(out.Pix[4*i+3]) * uint16(mask.Pix[i])
		out.Pix[4*i+3] = uint8((a + 127) / 255)
	}
	return out
}

// dropShadow returns a canvas the size of img with a soft black shadow of
// img's alpha, offset down by dy, under img.
func dropShadow(img *image.NRGBA, dy int, sigma, opacity float64) *image.NRGBA {
	b := img.Bounds()
	shadow := image.NewNRGBA(b)
	for i := 0; i+3 < len(img.Pix); i += 4 {
		shadow.Pix[i+3] = uint8(math.Round(float64(img.Pix[i+3]) * opacity))
	}
	shadow = imaging.Blur(shadow, sigma)
	out := image.NewNRGBA(b)
	draw.Draw(out, b.Add(image.Pt(0, dy)), shadow, b.Min, draw.Over)
	draw.Draw(out, b, img, b.Min, draw.Over)
	return out
}

// silhouette keeps img's alpha and paints every pixel white: Android's
// monochrome (themed) icon layer.
func silhouette(img *image.NRGBA) *image.NRGBA {
	out := imaging.Clone(img)
	for i := 0; i+3 < len(out.Pix); i += 4 {
		out.Pix[i], out.Pix[i+1], out.Pix[i+2] = 255, 255, 255
	}
	return out
}

// extendEdges draws img (side s) centered on a canvas of side size and fills
// the margin by repeating img's edge pixels.
func extendEdges(img *image.NRGBA, size int) *image.NRGBA {
	s := img.Bounds().Dx()
	off := (size - s) / 2
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	clamp := func(v int) int { return min(max(v-off, 0), s-1) }
	for y := 0; y < size; y++ {
		sy := clamp(y)
		for x := 0; x < size; x++ {
			sx := clamp(x)
			copy(out.Pix[y*out.Stride+4*x:y*out.Stride+4*x+4], img.Pix[sy*img.Stride+4*sx:sy*img.Stride+4*sx+4])
		}
	}
	return out
}

// place scales art (square) to side s and centers it on a transparent canvas
// of side size.
func place(art *image.NRGBA, size int, s int) *image.NRGBA {
	canvas := imaging.New(size, size, color.NRGBA{})
	if s <= 0 {
		return canvas
	}
	scaled := scaleTo(art, s)
	off := (size - s) / 2
	return imaging.Overlay(canvas, scaled, image.Pt(off, off), 1.0)
}

// onColor composites img over an opaque color.
func onColor(img *image.NRGBA, c color.NRGBA) *image.NRGBA {
	b := img.Bounds()
	return imaging.Overlay(imaging.New(b.Dx(), b.Dy(), c), img, image.Point{}, 1.0)
}

// scaleTo resizes a square image to side s.
func scaleTo(img *image.NRGBA, s int) *image.NRGBA {
	if img.Bounds().Dx() == s && img.Bounds().Dy() == s {
		return imaging.Clone(img)
	}
	return imaging.Resize(img, s, s, imaging.Lanczos)
}
