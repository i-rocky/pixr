package image

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Every readable format must decode to the reference picture. A crash, a
// garbled decode or a wrong orientation all fail here.
func TestDecodeMatchesReference(t *testing.T) {
	ref := refImage(t)
	tests := []struct {
		file    string
		format  Format
		maxRMSE float64
		heic    bool
	}{
		{"ref.png", FormatPNG, 0, false},
		{"ref.jpg", FormatJPEG, 0.03, false},
		{"ref.gif", FormatGIF, 0.06, false},
		{"ref.bmp", FormatBMP, 0, false},
		{"ref.tiff", FormatTIFF, 0, false},
		{"ref.webp", FormatWebP, 0.04, false},
		{"ref.avif", FormatAVIF, 0.05, false},
		{"ref_lossy.jxl", FormatJXL, 0.03, false},
		{"ref_16bit.jxl", FormatJXL, 0.005, false},
		{"ref.heic", FormatHEIC, 0.04, true},
		{"ref_10bit.heic", FormatHEIC, 0.04, true},
		// Orientation metadata must be applied.
		{"rot6.jpg", FormatJPEG, 0.03, false},
		{"irot.heic", FormatHEIC, 0.04, true},
		{"imir.heic", FormatHEIC, 0.04, true},
		{"irot.avif", FormatAVIF, 0.05, false},
		{"rot6.webp", FormatWebP, 0.04, false},
		// Detected by content, not by (wrong or missing) extension.
		{"webp_named.jpg", FormatWebP, 0.04, false},
		{"noext", FormatPNG, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			if tt.heic && !heicSupported {
				t.Skip("HEIC needs a cgo build")
			}
			pic := openFixture(t, tt.file)
			if pic.Format != tt.format {
				t.Errorf("format = %s, want %s", pic.Format, tt.format)
			}
			if len(pic.Frames) != 1 {
				t.Errorf("frames = %d, want 1", len(pic.Frames))
			}
			if d := rmse(t, pic.Frames[0], ref); d > tt.maxRMSE {
				t.Errorf("RMSE vs reference = %.4f, want <= %.4f", d, tt.maxRMSE)
			}
			checkKeyColors(t, pic.Frames[0])
		})
	}
}

// checkKeyColors samples flat areas of the reference. A color-range or
// channel-order bug shifts these by 12+ levels even when the overall error
// stays small.
func checkKeyColors(t *testing.T, img image.Image) {
	t.Helper()
	samples := []struct {
		x, y int
		want color.NRGBA
	}{
		{16, 14, color.NRGBA{0, 200, 0, 255}},   // green block
		{48, 59, color.NRGBA{240, 220, 0, 255}}, // yellow bar
		{1, 40, color.NRGBA{255, 40, 0, 255}},   // left edge of the gradient
		{94, 40, color.NRGBA{0, 40, 255, 255}},  // right edge of the gradient
	}
	for _, s := range samples {
		if got := nrgbaAt(img, s.x, s.y); !near(got, s.want, 8) {
			t.Errorf("pixel (%d,%d) = %v, want %v ±8", s.x, s.y, got, s.want)
		}
	}
}

func TestDecodeAlpha(t *testing.T) {
	want := openFixture(t, "ref_alpha.png").Frames[0]
	got := openFixture(t, "ref_alpha.webp").Frames[0]
	if d := rmse(t, got, want); d > 0.01 {
		t.Fatalf("lossless WebP with alpha RMSE = %.4f", d)
	}
	if a := nrgbaAt(got, 0, 0).A; a != 0 {
		t.Fatalf("corner alpha = %d, want 0", a)
	}
}

func TestDecodeICOPicksLargestImage(t *testing.T) {
	pic := openFixture(t, "ref.ico")
	if s := pic.Bounds().Size(); s.X != 48 || s.Y != 48 {
		t.Fatalf("size = %v, want 48x48", s)
	}
}

func TestDecodeAnimatedGIF(t *testing.T) {
	pic := openFixture(t, "anim.gif")
	checkAnimation(t, pic)
	if pic.LoopCount != 0 {
		t.Errorf("loop count = %d, want 0 (forever)", pic.LoopCount)
	}
	if want := []int{200, 300, 400}; !equalInts(pic.Delays, want) {
		t.Errorf("delays = %v, want %v", pic.Delays, want)
	}
}

func TestDecodeAnimatedWebP(t *testing.T) {
	checkAnimation(t, openFixture(t, "anim.webp"))
}

// checkAnimation verifies the red / green-with-hole / blue fixture frames.
func checkAnimation(t *testing.T, pic *Picture) {
	t.Helper()
	if len(pic.Frames) != 3 {
		t.Fatalf("frames = %d, want 3", len(pic.Frames))
	}
	want := []color.NRGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}}
	for i, f := range pic.Frames {
		if s := f.Bounds().Size(); s.X != 40 || s.Y != 30 {
			t.Fatalf("frame %d size = %v, want 40x30", i, s)
		}
		if c := nrgbaAt(f, 2, 2); !near(c, want[i], 8) {
			t.Errorf("frame %d color = %v, want %v", i, c, want[i])
		}
	}
	if a := nrgbaAt(pic.Frames[1], 20, 15).A; a != 0 {
		t.Errorf("frame 1 hole alpha = %d, want 0", a)
	}
}

func TestDecodeICCProfile(t *testing.T) {
	want := readFixture(t, "icc.bin")
	for _, f := range []string{"icc.jpg", "icc.png"} {
		if got := openFixture(t, f).ICC; !bytes.Equal(got, want) {
			t.Errorf("%s: ICC profile = %d bytes, want the %d-byte fixture", f, len(got), len(want))
		}
	}
	if icc := openFixture(t, "ref.jpg").ICC; icc != nil {
		t.Errorf("ref.jpg has no profile, got %d bytes", len(icc))
	}
}

func TestSniffFormat(t *testing.T) {
	tests := map[string]Format{
		"ref.png": FormatPNG, "ref.jpg": FormatJPEG, "ref.gif": FormatGIF, "ref.bmp": FormatBMP,
		"ref.tiff": FormatTIFF, "ref.webp": FormatWebP, "ref.avif": FormatAVIF, "ref.heic": FormatHEIC,
		"ref_lossy.jxl": FormatJXL, "ref_16bit.jxl": FormatJXL, "ref.ico": FormatICO, "ref.jp2": FormatJP2,
	}
	for file, want := range tests {
		if got, ok := sniffFormat(readFixture(t, file)); !ok || got != want {
			t.Errorf("%s: sniffed %q (ok=%v), want %s", file, got, ok, want)
		}
	}
	if _, ok := sniffFormat([]byte("not an image")); ok {
		t.Error("plain text was sniffed as an image")
	}
}

func TestDecodeErrors(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tests := []struct {
		path string
		want string
	}{
		{fixture("ref.jp2"), "JPEG 2000 images is not supported"},
		{fixture("truncated.png"), "failed to decode PNG"},
		{filepath.Join(dir, "missing.png"), "failed to open file"},
		{write("empty.png", nil), "failed to decode PNG"},
		{write("garbage.webp", []byte("garbage garbage garbage")), "failed to decode WebP"},
		{write("garbage", []byte("garbage garbage garbage")), "no file extension"},
		{write("garbage.xyz", []byte("garbage garbage garbage")), "unsupported image format"},
	}
	for _, tt := range tests {
		t.Run(filepath.Base(tt.path), func(t *testing.T) {
			_, err := Open(tt.path)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

// A header that declares a gigantic image must be rejected before decoding
// allocates it.
func TestDecodeRejectsHugeImageQuickly(t *testing.T) {
	var png bytes.Buffer
	png.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(typ string, body []byte) {
		_ = binary.Write(&png, binary.BigEndian, uint32(len(body)))
		png.WriteString(typ)
		png.Write(body)
		_ = binary.Write(&png, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), body...)))
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], 60000)
	binary.BigEndian.PutUint32(ihdr[4:], 60000)
	ihdr[8], ihdr[9] = 8, 6 // 8-bit RGBA
	chunk("IHDR", ihdr)
	chunk("IEND", nil)

	start := time.Now()
	_, err := Decode(png.Bytes(), FormatPNG)
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("error = %v, want a too-large error", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("rejecting took %v", d)
	}
}

func TestHEICWithoutCgoFailsCleanly(t *testing.T) {
	if heicSupported {
		t.Skip("cgo build supports HEIC")
	}
	_, err := Open(fixture("ref.heic"))
	if err == nil || !strings.Contains(err.Error(), "without cgo") {
		t.Fatalf("error = %v", err)
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
