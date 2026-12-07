package image

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gen2brain/webp"
	ico "github.com/sergeymakinen/go-ico"
)

// Every writable format must round-trip the reference image: written by
// Process, recognized by its signature, and decoded back to the same picture.
func TestEncodeRoundTrip(t *testing.T) {
	ref := refImage(t)
	tests := []struct {
		ext      string
		format   Format
		lossless bool
		maxRMSE  float64
	}{
		{"png", FormatPNG, false, 0},
		{"jpg", FormatJPEG, false, 0.04},
		{"jpeg", FormatJPEG, false, 0.04},
		{"gif", FormatGIF, false, 0.03},
		{"bmp", FormatBMP, false, 0},
		{"tiff", FormatTIFF, false, 0},
		{"tif", FormatTIFF, false, 0},
		{"webp", FormatWebP, false, 0.04},
		{"webp", FormatWebP, true, 0},
		{"avif", FormatAVIF, false, 0.05},
		{"avif", FormatAVIF, true, 0.01},
		{"jxl", FormatJXL, false, 0.04},
		{"jxl", FormatJXL, true, 0},
	}
	for _, tt := range tests {
		name := tt.ext
		if tt.lossless {
			name += "_lossless"
		}
		t.Run(name, func(t *testing.T) {
			out, res := process(t, fixture("ref.png"), "out."+tt.ext, opts(func(o *ProcessOptions) {
				o.Lossless = tt.lossless
			}))
			if res.Format != tt.format || res.Width != 96 || res.Height != 64 || res.Frames != 1 {
				t.Errorf("result = %+v", res)
			}
			if got := sniffFile(t, out); got != tt.format {
				t.Fatalf("output signature is %s, want %s", got, tt.format)
			}
			back := openPath(t, out).Frames[0]
			if d := rmse(t, back, ref); d > tt.maxRMSE {
				t.Errorf("round-trip RMSE = %.4f, want <= %.4f", d, tt.maxRMSE)
			}
		})
	}
}

// JPEG, PNG and GIF output must also be readable by the standard library,
// independently of pixr's own decoders.
func TestOutputReadableByStandardDecoders(t *testing.T) {
	for _, ext := range []string{"jpg", "png", "gif"} {
		out, _ := process(t, fixture("icc.jpg"), "out."+ext, DefaultOptions())
		f, err := os.Open(out)
		if err != nil {
			t.Fatal(err)
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			t.Fatalf("%s: standard decoder failed: %v", ext, err)
		}
		if s := img.Bounds().Size(); s.X != 96 || s.Y != 64 {
			t.Errorf("%s: size %v", ext, s)
		}
	}
}

func TestICOOutputContainsStandardSizes(t *testing.T) {
	out, _ := process(t, fixture("ref.png"), "icon.ico", opts(func(o *ProcessOptions) {
		o.Width, o.Height = 256, 256
	}))
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	imgs, err := ico.DecodeAll(f)
	if err != nil {
		t.Fatal(err)
	}
	var sizes []int
	for _, img := range imgs {
		sizes = append(sizes, img.Bounds().Dx())
	}
	if want := []int{256, 128, 64, 48, 32, 24, 16}; !equalInts(sizes, want) {
		t.Fatalf("icon sizes = %v, want %v", sizes, want)
	}
}

func TestICNSOutput(t *testing.T) {
	out, _ := process(t, fixture("ref.png"), "icon.icns", opts(func(o *ProcessOptions) {
		o.Width, o.Height = 512, 512
	}))
	pic := openPath(t, out)
	if s := pic.Bounds().Size(); s.X != 512 || s.Y != 512 {
		t.Fatalf("largest icon = %v, want 512x512", s)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := icnsEntries(data)
	if err != nil {
		t.Fatal(err)
	}
	// Every 1x and @2x slot up to 512x512 (256x256@2x); not 512x512@2x.
	want := map[string]int{"icp4": 16, "icp5": 32, "ic11": 32, "icp6": 64, "ic12": 64, "ic07": 128,
		"ic08": 256, "ic13": 256, "ic09": 512, "ic14": 512}
	if fmt.Sprint(entries) != fmt.Sprint(want) {
		t.Errorf("entries %v, want %v", entries, want)
	}
}

func TestEncodeICNS(t *testing.T) {
	var buf bytes.Buffer
	if err := EncodeICNS(&buf, solid(1024, 1024, red)); err != nil {
		t.Fatal(err)
	}
	entries, err := icnsEntries(buf.Bytes())
	if err != nil || len(entries) != 11 || entries["ic10"] != 1024 {
		t.Errorf("1024 icon entries %v, %v", entries, err)
	}
	buf.Reset()
	if err := EncodeICNS(&buf, solid(16, 16, red)); err != nil {
		t.Fatal(err)
	}
	if entries, _ := icnsEntries(buf.Bytes()); len(entries) != 1 || entries["icp4"] != 16 {
		t.Errorf("16 icon entries %v", entries)
	}
	for _, bad := range []image.Image{solid(10, 10, red), solid(64, 32, red)} {
		if err := EncodeICNS(&buf, bad); err == nil {
			t.Errorf("%v accepted", bad.Bounds())
		}
	}
	if _, err := icnsEntries([]byte("icns\x00\x00\x00\x09x")); err == nil {
		t.Errorf("corrupt ICNS accepted")
	}
}

// icnsEntry is one ICNS entry: a type, a length that includes the 8-byte
// header, and the payload.
func icnsEntry(typ string, payload []byte) []byte {
	b := append([]byte(typ), 0, 0, 0, 0)
	binary.BigEndian.PutUint32(b[4:], uint32(8+len(payload)))
	return append(b, payload...)
}

func pngOf(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// An ICNS file laid out like iconutil's, with a table of contents, a version,
// legacy RLE bitmaps and masks, an ARGB entry and PNG entries: the largest
// PNG is the picture.
func TestDecodeICNSRealLayout(t *testing.T) {
	body := bytes.Join([][]byte{
		icnsEntry("TOC ", []byte("ic07\x00\x00\x10\x00")),
		icnsEntry("icnV", []byte{0x42, 0x40, 0, 0}),
		icnsEntry("is32", bytes.Repeat([]byte{0x7f}, 300)),
		icnsEntry("s8mk", bytes.Repeat([]byte{0xff}, 256)),
		icnsEntry("ic04", append([]byte("ARGB"), bytes.Repeat([]byte{1}, 50)...)),
		icnsEntry("ic07", pngOf(t, solid(128, 128, blue))),
		icnsEntry("ic09", pngOf(t, solid(512, 512, red))),
		icnsEntry("ic08", pngOf(t, solid(256, 256, blue))),
		icnsEntry("info", []byte("<?xml version=\"1.0\"?><plist/>")),
	}, nil)
	file := append([]byte("icns\x00\x00\x00\x00"), body...)
	binary.BigEndian.PutUint32(file[4:], uint32(len(file)))

	pic, err := Decode(file, FormatICNS)
	if err != nil {
		t.Fatal(err)
	}
	if s := pic.Bounds().Size(); s.X != 512 || !near(nrgbaAt(pic.Frames[0], 10, 10), red, 0) {
		t.Errorf("decoded %v %v, want the 512px red entry", s, nrgbaAt(pic.Frames[0], 10, 10))
	}
	cfg, err := decodeConfig(file, FormatICNS)
	if err != nil || cfg.Width != 512 {
		t.Errorf("config %+v, %v", cfg, err)
	}

	// Truncated after the PNG entries still yields the largest complete one.
	cut := file[:len(file)-10]
	if pic, err := Decode(cut, FormatICNS); err != nil || pic.Bounds().Dx() != 512 {
		t.Errorf("truncated file: %v", err)
	}
	legacy := append([]byte("icns\x00\x00\x00\x00"), icnsEntry("is32", make([]byte, 40))...)
	binary.BigEndian.PutUint32(legacy[4:], uint32(len(legacy)))
	if _, err := Decode(legacy, FormatICNS); err == nil || !strings.Contains(err.Error(), "no PNG images") {
		t.Errorf("legacy-only ICNS: %v", err)
	}
}

func TestOutputDimensionRules(t *testing.T) {
	tests := []struct {
		out  string
		w, h int
		want string
	}{
		{"x.ico", 512, 512, "ICO images can be at most 256x256"},
		{"x.webp", 20000, 100, "WebP images can be at most 16383x16383"},
		{"x.icns", 512, 256, "ICNS icons must be square"},
		{"x.icns", 8, 8, "at least 16x16"},
		{"x.png", 100000, 100000, "too large"},
		{"x.png", 30000, 30000, "too large"},
	}
	for _, tt := range tests {
		t.Run(tt.out, func(t *testing.T) {
			start := time.Now()
			_, err := Process(fixture("ref.png"), filepath.Join(t.TempDir(), tt.out), opts(func(o *ProcessOptions) {
				o.Width, o.Height = tt.w, tt.h
			}))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
			if d := time.Since(start); d > time.Second {
				t.Fatalf("rejecting took %v; it must fail before allocating", d)
			}
		})
	}
}

// A failed run must never leave a new file, a partial file or a temp file,
// and must not touch an existing output.
func TestFailedWritesLeaveNoTrace(t *testing.T) {
	tests := []struct {
		name, input, output string
		w, h                int
	}{
		{"read-only output format", "ref.png", "out.jp2", 0, 0},
		{"heic output", "ref.png", "out.heic", 0, 0},
		{"unknown output format", "ref.png", "out.xyz", 0, 0},
		{"no output extension", "ref.png", "out", 0, 0},
		{"undecodable input", "truncated.png", "out.png", 0, 0},
		{"icon too large", "ref.png", "out.ico", 300, 300},
		{"icns not square", "ref.png", "out.icns", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, existing := range []bool{false, true} {
				dir := t.TempDir()
				out := filepath.Join(dir, tt.output)
				if existing {
					if err := os.WriteFile(out, []byte("keep me"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				_, err := Process(fixture(tt.input), out, opts(func(o *ProcessOptions) {
					o.Width, o.Height = tt.w, tt.h
				}))
				if err == nil {
					t.Fatal("expected an error")
				}
				entries, _ := os.ReadDir(dir)
				if existing {
					if b, _ := os.ReadFile(out); string(b) != "keep me" {
						t.Errorf("existing output changed to %q", b)
					}
					if len(entries) != 1 {
						t.Errorf("dir has %d entries, want only the existing file", len(entries))
					}
				} else if len(entries) != 0 {
					t.Errorf("left behind: %s", entries[0].Name())
				}
			}
		})
	}
}

func TestOutputFormatCheckedBeforeReadingInput(t *testing.T) {
	_, err := Process("does-not-exist.png", filepath.Join(t.TempDir(), "out.jp2"), DefaultOptions())
	if err == nil || !strings.Contains(err.Error(), "writing JPEG 2000 images is not supported") {
		t.Fatalf("error = %v", err)
	}
}

func TestReplacesExistingOutputAndKeepsItsMode(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out.png")
	if err := os.WriteFile(out, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := Process(fixture("ref.png"), out, DefaultOptions()); err != nil {
		t.Fatal(err)
	}
	if sniffFile(t, out) != FormatPNG {
		t.Fatal("output not replaced")
	}
	if st, _ := os.Stat(out); runtime.GOOS != "windows" && st.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640", st.Mode().Perm())
	}
}

func TestInPlaceConversion(t *testing.T) {
	p := filepath.Join(t.TempDir(), "same.png")
	if err := os.WriteFile(p, readFixture(t, "ref.png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Process(p, p, opts(func(o *ProcessOptions) { o.Width = 48 })); err != nil {
		t.Fatal(err)
	}
	if s := openPath(t, p).Bounds().Size(); s.X != 48 || s.Y != 32 {
		t.Fatalf("size = %v, want 48x32", s)
	}
}

func TestDefaultsKeepSizeAndOneSideKeepsAspect(t *testing.T) {
	tests := []struct {
		w, h, wantW, wantH int
	}{
		{0, 0, 96, 64},
		{48, 0, 48, 32},
		{0, 128, 192, 128},
		{200, 50, 200, 50},
	}
	for _, tt := range tests {
		out, res := process(t, fixture("ref.png"), "out.png", opts(func(o *ProcessOptions) {
			o.Width, o.Height = tt.w, tt.h
		}))
		s := openPath(t, out).Bounds().Size()
		if s.X != tt.wantW || s.Y != tt.wantH || res.Width != tt.wantW || res.Height != tt.wantH {
			t.Errorf("-w %d -H %d: got %v (result %dx%d), want %dx%d", tt.w, tt.h, s, res.Width, res.Height, tt.wantW, tt.wantH)
		}
	}
}

func TestOrientationAppliedEndToEnd(t *testing.T) {
	out, res := process(t, fixture("rot6.jpg"), "out.png", DefaultOptions())
	if res.Width != 96 || res.Height != 64 {
		t.Fatalf("result %dx%d, want 96x64", res.Width, res.Height)
	}
	if d := rmse(t, openPath(t, out).Frames[0], refImage(t)); d > 0.03 {
		t.Fatalf("RMSE = %.4f", d)
	}
}

func TestTransparencyWithoutAlphaOutput(t *testing.T) {
	tests := []struct {
		ext string
		pad color.NRGBA
		// wantCorner is the expected color where the source is transparent.
		wantCorner color.NRGBA
	}{
		{"jpg", color.NRGBA{255, 255, 255, 255}, color.NRGBA{255, 255, 255, 255}},
		{"jpg", color.NRGBA{255, 0, 0, 255}, color.NRGBA{255, 0, 0, 255}},
		{"jpg", color.NRGBA{}, color.NRGBA{255, 255, 255, 255}},
		{"bmp", color.NRGBA{0, 0, 255, 255}, color.NRGBA{0, 0, 255, 255}},
	}
	for _, tt := range tests {
		out, _ := process(t, fixture("ref_alpha.png"), "out."+tt.ext, opts(func(o *ProcessOptions) { o.PadColor = tt.pad }))
		img := openPath(t, out).Frames[0]
		if c := nrgbaAt(img, 1, 1); !near(c, tt.wantCorner, 6) {
			t.Errorf("%s pad %v: corner = %v, want %v (transparency must not turn black)", tt.ext, tt.pad, c, tt.wantCorner)
		}
	}
}

func TestAlphaPreservedInAlphaFormats(t *testing.T) {
	for _, ext := range []string{"png", "webp", "avif", "tiff", "jxl", "gif"} {
		out, _ := process(t, fixture("ref_alpha.png"), "out."+ext, opts(func(o *ProcessOptions) { o.Lossless = true }))
		img := openPath(t, out).Frames[0]
		if a := nrgbaAt(img, 0, 0).A; a != 0 {
			t.Errorf("%s: corner alpha = %d, want 0", ext, a)
		}
		if a := nrgbaAt(img, 48, 32).A; a != 255 {
			t.Errorf("%s: center alpha = %d, want 255", ext, a)
		}
	}
}

func TestICCProfileCarriedThrough(t *testing.T) {
	want := readFixture(t, "icc.bin")
	for _, tt := range []struct{ in, out string }{
		{"icc.jpg", "out.jpg"}, {"icc.png", "out.png"}, {"icc.jpg", "out.png"}, {"icc.png", "out.jpg"},
	} {
		out, res := process(t, fixture(tt.in), tt.out, opts(func(o *ProcessOptions) { o.Width = 48 }))
		data, _ := os.ReadFile(out)
		var got []byte
		if strings.HasSuffix(tt.out, ".jpg") {
			got = jpegICC(data)
			if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
				t.Errorf("%s -> %s: invalid JPEG: %v", tt.in, tt.out, err)
			}
		} else {
			got = pngICC(data)
			if _, err := png.Decode(bytes.NewReader(data)); err != nil {
				t.Errorf("%s -> %s: invalid PNG: %v", tt.in, tt.out, err)
			}
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s -> %s: profile %d bytes, want %d", tt.in, tt.out, len(got), len(want))
		}
		if len(res.Warnings) != 0 {
			t.Errorf("%s -> %s: unexpected warnings %v", tt.in, tt.out, res.Warnings)
		}
	}
	_, res := process(t, fixture("icc.jpg"), "out.webp", DefaultOptions())
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "color profile") {
		t.Errorf("webp output warnings = %v, want a color-profile warning", res.Warnings)
	}
}

func TestJPEGICCSplitAcrossSegments(t *testing.T) {
	icc := bytes.Repeat([]byte{1, 2, 3, 4, 5}, 30000) // 150 KB: needs 3 APP2 segments
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, refImage(t), nil); err != nil {
		t.Fatal(err)
	}
	data := embedJPEGICC(buf.Bytes(), icc)
	if got := jpegICC(data); !bytes.Equal(got, icc) {
		t.Fatalf("got %d bytes back, want %d", len(got), len(icc))
	}
	if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
}

func TestAnimationPreserved(t *testing.T) {
	for _, in := range []string{"anim.gif", "anim.webp"} {
		for _, ext := range []string{"gif", "webp", "avif"} {
			t.Run(in+"->"+ext, func(t *testing.T) {
				out, res := process(t, fixture(in), "out."+ext, opts(func(o *ProcessOptions) { o.Lossless = true }))
				if res.Frames != 3 || len(res.Warnings) != 0 {
					t.Fatalf("result %+v", res)
				}
				checkAnimation(t, openPath(t, out))
			})
		}
	}
}

func TestAnimatedGIFTimingAndLoop(t *testing.T) {
	out, _ := process(t, fixture("anim.gif"), "out.gif", opts(func(o *ProcessOptions) { o.Width = 80 }))
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	g, err := gif.DecodeAll(f)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{20, 30, 40}; !equalInts(g.Delay, want) {
		t.Errorf("delays = %v, want %v", g.Delay, want)
	}
	if g.LoopCount != 0 || g.Config.Width != 80 || g.Config.Height != 60 {
		t.Errorf("loop %d, size %dx%d", g.LoopCount, g.Config.Width, g.Config.Height)
	}
}

func TestAnimatedWebPTiming(t *testing.T) {
	out, _ := process(t, fixture("anim.gif"), "out.webp", DefaultOptions())
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	anim, err := webp.DecodeAll(f)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{200, 300, 400}; !equalInts(anim.Delay, want) {
		t.Errorf("delays = %v, want %v", anim.Delay, want)
	}
}

func TestAnimationToStillFormatWarns(t *testing.T) {
	_, res := process(t, fixture("anim.gif"), "out.png", DefaultOptions())
	if res.Frames != 1 || len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "only the first frame") {
		t.Fatalf("result %+v", res)
	}
}

func TestGIFLoopCountConversion(t *testing.T) {
	for loops, want := range map[int]int{0: 0, 1: -1, 2: 1, 5: 4} {
		if got := gifLoopCount(loops); got != want {
			t.Errorf("gifLoopCount(%d) = %d, want %d", loops, got, want)
		}
	}
}

func TestQualityAffectsLossyOutput(t *testing.T) {
	for _, ext := range []string{"jpg", "webp", "avif", "jxl"} {
		low, _ := process(t, fixture("ref.png"), "low."+ext, opts(func(o *ProcessOptions) { o.Quality = 5; o.Width = 400 }))
		high, _ := process(t, fixture("ref.png"), "high."+ext, opts(func(o *ProcessOptions) { o.Quality = 95; o.Width = 400 }))
		ls, _ := os.Stat(low)
		hs, _ := os.Stat(high)
		if ls.Size() >= hs.Size() {
			t.Errorf("%s: quality 5 is %d bytes, quality 95 is %d", ext, ls.Size(), hs.Size())
		}
	}
	if UsesQuality(FormatPNG) || !UsesQuality(FormatJPEG) {
		t.Error("UsesQuality is wrong")
	}
}

func TestFormatOverride(t *testing.T) {
	out, res := process(t, fixture("ref.png"), "out.png", opts(func(o *ProcessOptions) { o.OutputFormat = "jpg" }))
	if res.Format != FormatJPEG || sniffFile(t, out) != FormatJPEG {
		t.Fatalf("format %s, file %s", res.Format, sniffFile(t, out))
	}
}

func TestProcessValidation(t *testing.T) {
	tests := []struct {
		mod  func(*ProcessOptions)
		want string
	}{
		{func(o *ProcessOptions) { o.Width = -1 }, "must not be negative"},
		{func(o *ProcessOptions) { o.Quality = 0 }, "quality must be between 1 and 100"},
		{func(o *ProcessOptions) { o.Quality = 101 }, "quality must be between 1 and 100"},
		{func(o *ProcessOptions) { o.ResizeMode = "zoom" }, "unknown resize mode"},
		{func(o *ProcessOptions) { o.OutputFormat = "nope" }, "unsupported image format"},
	}
	for _, tt := range tests {
		_, err := Process(fixture("ref.png"), filepath.Join(t.TempDir(), "o.png"), opts(tt.mod))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("error = %v, want %q", err, tt.want)
		}
	}
}

func TestProcessImageWrapper(t *testing.T) {
	out := filepath.Join(t.TempDir(), "o.webp")
	if err := ProcessImage(fixture("ref.png"), out, DefaultOptions()); err != nil {
		t.Fatal(err)
	}
	if img, err := OpenImage(out); err != nil || img.Bounds().Dx() != 96 {
		t.Fatalf("OpenImage: %v", err)
	}
}
