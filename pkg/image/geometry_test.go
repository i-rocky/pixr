package image

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
)

var (
	red  = color.NRGBA{255, 0, 0, 255}
	blue = color.NRGBA{0, 0, 255, 255}
)

func TestTargetSize(t *testing.T) {
	tests := []struct {
		srcW, srcH, w, h, wantW, wantH int
	}{
		{832, 1216, 0, 0, 832, 1216},        // no size: keep original
		{832, 1216, 3840, 2160, 3840, 2160}, // box
		{800, 600, 400, 0, 400, 300},        // width only keeps aspect
		{800, 600, 0, 300, 400, 300},        // height only keeps aspect
		{800, 600, 1600, 0, 1600, 1200},     // upscale by width
		{1000, 1, 10, 0, 10, 1},             // never rounds to 0
		{3, 2, 0, 1, 2, 1},
	}
	for _, tt := range tests {
		w, h := TargetSize(tt.srcW, tt.srcH, tt.w, tt.h)
		if w != tt.wantW || h != tt.wantH {
			t.Errorf("TargetSize(%d,%d,%d,%d) = %dx%d, want %dx%d", tt.srcW, tt.srcH, tt.w, tt.h, w, h, tt.wantW, tt.wantH)
		}
	}
}

// For every combination of source shape, box shape and scale direction, check
// the exact geometry each mode produces. A solid red source on a blue pad makes
// the placed content measurable. This is the check that would have caught fit
// mode refusing to upscale.
func TestResizeGeometry(t *testing.T) {
	sources := [][2]int{{100, 50}, {50, 100}, {832, 1216}, {64, 64}, {3, 7}, {1, 1}}
	boxes := [][2]int{{3840, 2160}, {2160, 3840}, {200, 200}, {10, 10}, {1, 1}, {100, 50}, {7, 300}}
	for _, s := range sources {
		for _, b := range boxes {
			src := solid(s[0], s[1], red)
			name := fmt.Sprintf("%dx%d_in_%dx%d", s[0], s[1], b[0], b[1])
			t.Run(name, func(t *testing.T) {
				for _, mode := range []ResizeMode{ResizeModeFit, ResizeModeFill, ResizeModeStretch} {
					out := Resize(src, b[0], b[1], mode, blue)
					if sz := out.Bounds().Size(); sz.X != b[0] || sz.Y != b[1] {
						t.Fatalf("%s: output %v, want %dx%d", mode, sz, b[0], b[1])
					}
					content := boundsOf(out, func(c color.NRGBA) bool { return c.R > 127 })
					switch mode {
					case ResizeModeFill, ResizeModeStretch:
						if content != out.Bounds() {
							t.Errorf("%s: content %v, want the whole canvas", mode, content)
						}
					case ResizeModeFit:
						checkFit(t, s[0], s[1], b[0], b[1], content)
					}
				}
			})
		}
	}
}

// checkFit asserts the content is the source scaled by min(box/src) — up or
// down — touching the box on at least one axis and centered on the other.
func checkFit(t *testing.T, srcW, srcH, boxW, boxH int, content image.Rectangle) {
	t.Helper()
	scale := math.Min(float64(boxW)/float64(srcW), float64(boxH)/float64(srcH))
	wantW := max(1, min(boxW, int(math.Round(float64(srcW)*scale))))
	wantH := max(1, min(boxH, int(math.Round(float64(srcH)*scale))))
	// Lanczos ringing can bleed one pixel into the padding.
	if abs(content.Dx()-wantW) > 1 || abs(content.Dy()-wantH) > 1 {
		t.Errorf("fit: content %dx%d, want %dx%d (scale %.3f)", content.Dx(), content.Dy(), wantW, wantH, scale)
	}
	if content.Dx() != boxW && content.Dy() != boxH && abs(content.Dx()-boxW) > 1 && abs(content.Dy()-boxH) > 1 {
		t.Errorf("fit: content %v touches neither side of %dx%d", content, boxW, boxH)
	}
	left, right := content.Min.X, boxW-content.Max.X
	top, bottom := content.Min.Y, boxH-content.Max.Y
	if abs(left-right) > 2 || abs(top-bottom) > 2 {
		t.Errorf("fit: content %v not centered in %dx%d", content, boxW, boxH)
	}
}

// The reported case: 832x1216 portrait into 3840x2160 must fill the height.
func TestFitUpscalesPortraitIntoLandscape(t *testing.T) {
	out := Resize(solid(832, 1216, red), 3840, 2160, ResizeModeFit, blue)
	content := boundsOf(out, func(c color.NRGBA) bool { return c.R > 127 })
	if content.Dy() != 2160 || abs(content.Dx()-1478) > 1 {
		t.Fatalf("content = %v (%dx%d), want 1478x2160", content, content.Dx(), content.Dy())
	}
}

func TestFillCropsAroundCenter(t *testing.T) {
	// Left half red, right half blue; filling a square keeps the middle.
	src := solid(200, 100, red)
	for x := 100; x < 200; x++ {
		for y := 0; y < 100; y++ {
			src.SetNRGBA(x, y, blue)
		}
	}
	out := Resize(src, 50, 50, ResizeModeFill, color.NRGBA{})
	if c := nrgbaAt(out, 5, 25); !near(c, red, 10) {
		t.Errorf("left = %v, want red", c)
	}
	if c := nrgbaAt(out, 44, 25); !near(c, blue, 10) {
		t.Errorf("right = %v, want blue", c)
	}
}

func TestFitPaddingComposesTransparentSource(t *testing.T) {
	src := solid(100, 50, color.NRGBA{})
	for x := 40; x < 60; x++ {
		for y := 20; y < 30; y++ {
			src.SetNRGBA(x, y, red)
		}
	}
	// Padding added: transparent areas take the pad color.
	out := Resize(src, 100, 100, ResizeModeFit, blue)
	if c := nrgbaAt(out, 50, 5); c != blue {
		t.Errorf("padding = %v, want blue", c)
	}
	if c := nrgbaAt(out, 5, 50); c != blue {
		t.Errorf("transparent source area = %v, want blue", c)
	}
	if c := nrgbaAt(out, 50, 50); !near(c, red, 2) {
		t.Errorf("content = %v, want red", c)
	}
	// Transparent padding keeps the source's transparency.
	out = Resize(src, 100, 100, ResizeModeFit, color.NRGBA{})
	if a := nrgbaAt(out, 5, 50).A; a != 0 {
		t.Errorf("alpha = %d, want 0", a)
	}
	// No padding needed: transparency is kept even with an opaque pad color.
	out = Resize(src, 200, 100, ResizeModeFit, blue)
	if a := nrgbaAt(out, 5, 50).A; a != 0 {
		t.Errorf("unpadded alpha = %d, want 0", a)
	}
}

func TestFlattenColor(t *testing.T) {
	tests := map[color.NRGBA]color.NRGBA{
		{255, 0, 0, 255}:   {255, 0, 0, 255},
		{0, 0, 0, 0}:       {255, 255, 255, 255},
		{0, 0, 0, 128}:     {127, 127, 127, 255},
		{10, 20, 30, 255}:  {10, 20, 30, 255},
		{255, 255, 255, 0}: {255, 255, 255, 255},
	}
	for in, want := range tests {
		if got := flattenColor(in); got != want {
			t.Errorf("flattenColor(%v) = %v, want %v", in, got, want)
		}
	}
}

// boundsOf returns the smallest rectangle containing every pixel matching f.
func boundsOf(img *image.NRGBA, f func(color.NRGBA) bool) image.Rectangle {
	r := image.Rectangle{}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if f(img.NRGBAAt(x, y)) {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return r
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
