package image

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/disintegration/imaging"
)

func TestOutputSize(t *testing.T) {
	type tc struct {
		name         string
		srcW, srcH   int
		o            ProcessOptions
		wantW, wantH int
	}
	fit, fill, stretch := ResizeModeFit, ResizeModeFill, ResizeModeStretch
	tests := []tc{
		{"keep", 800, 600, ProcessOptions{}, 800, 600},
		{"scale half", 800, 600, ProcessOptions{Scale: 0.5}, 400, 300},
		{"scale up", 800, 600, ProcessOptions{Scale: 2}, 1600, 1200},
		{"scale tiny never 0", 800, 2, ProcessOptions{Scale: 0.01}, 8, 1},
		{"max landscape", 4000, 3000, ProcessOptions{MaxSide: 2048}, 2048, 1536},
		{"max portrait", 3000, 4000, ProcessOptions{MaxSide: 2048}, 1536, 2048},
		{"max square", 500, 500, ProcessOptions{MaxSide: 100}, 100, 100},
		{"max upscales", 100, 50, ProcessOptions{MaxSide: 400}, 400, 200},

		{"no-upscale width bigger", 800, 600, ProcessOptions{Width: 1600, NoUpscale: true}, 800, 600},
		{"no-upscale width smaller", 800, 600, ProcessOptions{Width: 400, NoUpscale: true}, 400, 300},
		{"no-upscale max bigger", 800, 600, ProcessOptions{MaxSide: 2048, NoUpscale: true}, 800, 600},
		{"no-upscale max smaller", 4000, 3000, ProcessOptions{MaxSide: 2048, NoUpscale: true}, 2048, 1536},
		{"no-upscale scale up", 800, 600, ProcessOptions{Scale: 1.5, NoUpscale: true}, 800, 600},
		{"no-upscale fit fits", 832, 1216, ProcessOptions{Width: 3840, Height: 2160, ResizeMode: fit, NoUpscale: true}, 832, 1216},
		{"no-upscale fit too tall", 1000, 3000, ProcessOptions{Width: 3840, Height: 2160, ResizeMode: fit, NoUpscale: true}, 3840, 2160},
		{"no-upscale fit smaller box", 4000, 3000, ProcessOptions{Width: 400, Height: 400, ResizeMode: fit, NoUpscale: true}, 400, 400},
		{"no-upscale fill clamps", 1000, 500, ProcessOptions{Width: 800, Height: 800, ResizeMode: fill, NoUpscale: true}, 800, 500},
		{"no-upscale fill both bigger", 300, 200, ProcessOptions{Width: 800, Height: 800, ResizeMode: fill, NoUpscale: true}, 300, 200},
		{"no-upscale stretch clamps", 1000, 500, ProcessOptions{Width: 800, Height: 800, ResizeMode: stretch, NoUpscale: true}, 800, 500},
		{"upscale allowed by default", 832, 1216, ProcessOptions{Width: 3840, Height: 2160, ResizeMode: fit}, 3840, 2160},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, h, _ := OutputSize(tt.srcW, tt.srcH, tt.o)
			if w != tt.wantW || h != tt.wantH {
				t.Errorf("OutputSize(%dx%d, %+v) = %dx%d, want %dx%d", tt.srcW, tt.srcH, tt.o, w, h, tt.wantW, tt.wantH)
			}
		})
	}
}

// With --no-upscale, no mode or size may ever draw the source larger than it
// is, and requests that only shrink must behave exactly as without it.
func TestNoUpscaleNeverEnlarges(t *testing.T) {
	sources := [][2]int{{100, 50}, {50, 100}, {64, 64}, {300, 7}}
	boxes := [][2]int{{200, 200}, {80, 80}, {100, 25}, {25, 100}, {1000, 30}, {0, 400}, {400, 0}, {30, 0}}
	for _, s := range sources {
		for _, b := range boxes {
			for _, mode := range []ResizeMode{ResizeModeFit, ResizeModeFill, ResizeModeStretch} {
				name := fmt.Sprintf("%dx%d_%dx%d_%s", s[0], s[1], b[0], b[1], mode)
				t.Run(name, func(t *testing.T) {
					o := ProcessOptions{Width: b[0], Height: b[1], ResizeMode: mode, NoUpscale: true}
					w, h, m := OutputSize(s[0], s[1], o)
					out := ResizeAnchored(solid(s[0], s[1], red), w, h, m, blue, AnchorCenter)
					content := boundsOf(out, func(c color.NRGBA) bool { return c.R > 127 })
					if content.Dx() > s[0] || content.Dy() > s[1] {
						t.Errorf("content %v is larger than the %dx%d source", content.Size(), s[0], s[1])
					}
					if mode != ResizeModeFit && (w > s[0] || h > s[1]) {
						t.Errorf("%s output %dx%d is larger than the source", mode, w, h)
					}
					o.NoUpscale = false
					w2, h2, _ := OutputSize(s[0], s[1], o)
					if w2 <= s[0] && h2 <= s[1] && (w2 != w || h2 != h) {
						t.Errorf("a shrinking request changed: %dx%d with --no-upscale, %dx%d without", w, h, w2, h2)
					}
				})
			}
		}
	}
}

func TestParseAnchor(t *testing.T) {
	for in, want := range map[string]Anchor{"": AnchorCenter, "TOP": AnchorTop, " bottom-right ": AnchorBottomRight, "north": AnchorTop, "west": AnchorLeft} {
		if got, err := ParseAnchor(in); err != nil || got != want {
			t.Errorf("ParseAnchor(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"middle", "top-center", "up"} {
		if _, err := ParseAnchor(bad); err == nil {
			t.Errorf("ParseAnchor(%q) accepted", bad)
		}
	}
}

// halves is a w x h image whose left (or top) half is red and the rest blue.
func halves(w, h int, vertical bool) *image.NRGBA {
	img := solid(w, h, blue)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if (!vertical && x < w/2) || (vertical && y < h/2) {
				img.SetNRGBA(x, y, red)
			}
		}
	}
	return img
}

func TestFillAnchor(t *testing.T) {
	wide, tall := halves(200, 100, false), halves(100, 200, true)
	tests := []struct {
		src    *image.NRGBA
		anchor Anchor
		want   color.NRGBA // the whole 100x100 crop
	}{
		{wide, AnchorLeft, red}, {wide, AnchorRight, blue},
		{wide, AnchorTopLeft, red}, {wide, AnchorBottomRight, blue},
		{tall, AnchorTop, red}, {tall, AnchorBottom, blue},
	}
	for _, tt := range tests {
		out := ResizeAnchored(tt.src, 100, 100, ResizeModeFill, color.NRGBA{}, tt.anchor)
		for _, p := range [][2]int{{0, 0}, {99, 0}, {0, 99}, {99, 99}, {50, 50}} {
			if c := nrgbaAt(out, p[0], p[1]); !near(c, tt.want, 2) {
				t.Errorf("%s: pixel %v = %v, want %v", tt.anchor, p, c, tt.want)
			}
		}
	}
	center := ResizeAnchored(wide, 100, 100, ResizeModeFill, color.NRGBA{}, AnchorCenter)
	if !near(nrgbaAt(center, 10, 50), red, 2) || !near(nrgbaAt(center, 90, 50), blue, 2) {
		t.Errorf("center crop should keep both halves")
	}
}

func TestFitAnchor(t *testing.T) {
	src := solid(100, 50, red) // fits 200x200 as 200x100
	tests := []struct {
		anchor Anchor
		minY   int
	}{{AnchorTop, 0}, {AnchorCenter, 50}, {AnchorBottom, 100}, {AnchorTopLeft, 0}, {AnchorBottomRight, 100}}
	for _, tt := range tests {
		out := ResizeAnchored(src, 200, 200, ResizeModeFit, blue, tt.anchor)
		got := boundsOf(out, func(c color.NRGBA) bool { return c.R > 127 })
		if want := image.Rect(0, tt.minY, 200, tt.minY+100); got != want {
			t.Errorf("%s: content %v, want %v", tt.anchor, got, want)
		}
	}
	tall := solid(50, 100, red) // fits 200x200 as 100x200
	for anchor, minX := range map[Anchor]int{AnchorLeft: 0, AnchorRight: 100, AnchorTopRight: 100, AnchorBottomLeft: 0} {
		out := ResizeAnchored(tall, 200, 200, ResizeModeFit, blue, anchor)
		got := boundsOf(out, func(c color.NRGBA) bool { return c.R > 127 })
		if want := image.Rect(minX, 0, minX+100, 200); got != want {
			t.Errorf("%s: content %v, want %v", anchor, got, want)
		}
	}
}

func TestProcessSizingOptions(t *testing.T) {
	tests := []struct {
		mod          func(*ProcessOptions)
		wantW, wantH int
	}{
		{func(o *ProcessOptions) { o.Scale = 0.5 }, 48, 32},
		{func(o *ProcessOptions) { o.MaxSide = 48 }, 48, 32},
		{func(o *ProcessOptions) { o.MaxSide = 192; o.NoUpscale = true }, 96, 64},
		{func(o *ProcessOptions) { o.Width, o.Height, o.NoUpscale = 300, 300, true }, 96, 64},
		{func(o *ProcessOptions) {
			o.Width, o.Height, o.ResizeMode, o.Anchor = 50, 50, ResizeModeFill, AnchorLeft
		}, 50, 50},
	}
	for i, tt := range tests {
		out, res := process(t, fixture("ref.png"), fmt.Sprintf("o%d.png", i), opts(tt.mod))
		pic := openPath(t, out)
		if b := pic.Bounds(); b.Dx() != tt.wantW || b.Dy() != tt.wantH || res.Width != tt.wantW || res.Height != tt.wantH {
			t.Errorf("case %d: output %v (result %dx%d), want %dx%d", i, b.Size(), res.Width, res.Height, tt.wantW, tt.wantH)
		}
	}
	// Left-anchored fill keeps the red edge of the reference image.
	out, _ := process(t, fixture("ref.png"), "left.png", opts(func(o *ProcessOptions) {
		o.Width, o.Height, o.ResizeMode, o.Anchor = 64, 64, ResizeModeFill, AnchorLeft
	}))
	if c := nrgbaAt(openPath(t, out).Frames[0], 1, 40); !near(c, color.NRGBA{255, 40, 0, 255}, 8) {
		t.Errorf("left-anchored crop lost the left edge: %v", c)
	}
}

func TestProcessOptionConflicts(t *testing.T) {
	bad := []func(*ProcessOptions){
		func(o *ProcessOptions) { o.Scale, o.Width = 0.5, 10 },
		func(o *ProcessOptions) { o.MaxSide, o.Height = 10, 10 },
		func(o *ProcessOptions) { o.MaxSide, o.Scale = 10, 0.5 },
		func(o *ProcessOptions) { o.MaxSide = -1 },
		func(o *ProcessOptions) { o.Scale = -1 },
		func(o *ProcessOptions) { o.TargetBytes = -1 },
		func(o *ProcessOptions) { o.TargetBytes, o.Lossless = 1000, true },
		func(o *ProcessOptions) { o.Anchor = "middle" },
	}
	for i, mod := range bad {
		if _, err := Process(fixture("ref.png"), filepath.Join(t.TempDir(), "x.jpg"), opts(mod)); err == nil {
			t.Errorf("case %d: accepted", i)
		}
	}
}

func encodeAt(t *testing.T, path string, f Format, q int) int {
	t.Helper()
	pic := openPath(t, path)
	var buf bytes.Buffer
	if err := encode(&buf, pic, f, opts(func(o *ProcessOptions) { o.Quality = q })); err != nil {
		t.Fatal(err)
	}
	return buf.Len()
}

func TestTargetBytes(t *testing.T) {
	big := filepath.Join(t.TempDir(), "big.png")
	if err := imaging.Save(imaging.Resize(refImage(t), 480, 320, imaging.Lanczos), big); err != nil {
		t.Fatal(err)
	}
	for _, f := range []Format{FormatJPEG, FormatWebP} {
		for _, target := range []int64{4000, 9000} {
			t.Run(fmt.Sprintf("%s_%d", f, target), func(t *testing.T) {
				out, res := process(t, big, "out."+Ext(f), opts(func(o *ProcessOptions) { o.TargetBytes = target }))
				st, err := os.Stat(out)
				if err != nil {
					t.Fatal(err)
				}
				if st.Size() > target || int64(res.Bytes) != st.Size() {
					t.Fatalf("output is %d bytes (result %d), target %d", st.Size(), res.Bytes, target)
				}
				if res.Quality < 1 || res.Quality > 100 {
					t.Fatalf("quality %d", res.Quality)
				}
				// The pick must be the highest quality that fits (allowing for
				// encoders that are not perfectly monotonic).
				if res.Quality < 100 && encodeAt(t, big, f, res.Quality+1) <= int(target) && encodeAt(t, big, f, min(100, res.Quality+5)) <= int(target) {
					t.Errorf("quality %d picked, but higher qualities also fit", res.Quality)
				}
			})
		}
	}

	out := filepath.Join(t.TempDir(), "tiny.jpg")
	_, err := Process(big, out, opts(func(o *ProcessOptions) { o.TargetBytes = 100 }))
	if err == nil || !strings.Contains(err.Error(), "even at quality 1") {
		t.Fatalf("unreachable target: err = %v", err)
	}
	if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
		t.Errorf("an output was written for an unreachable target")
	}
	_, err = Process(fixture("missing.png"), filepath.Join(t.TempDir(), "x.png"), opts(func(o *ProcessOptions) { o.TargetBytes = 1000 }))
	if err == nil || !strings.Contains(err.Error(), "lossy output format") {
		t.Errorf("PNG target size: err = %v (want a format error before reading the input)", err)
	}
}

func TestStdinStdout(t *testing.T) {
	var out bytes.Buffer
	o := opts(func(o *ProcessOptions) {
		o.Stdin = bytes.NewReader(readFixture(t, "ref.png"))
		o.Stdout = &out
		o.OutputFormat = "webp"
		o.Width = 48
	})
	res, err := Process(Stdio, Stdio, o)
	if err != nil {
		t.Fatal(err)
	}
	if f, ok := sniffFormat(out.Bytes()); !ok || f != FormatWebP || res.Bytes != out.Len() {
		t.Fatalf("stdout holds %v (%d bytes, result %d)", f, out.Len(), res.Bytes)
	}
	pic, err := Decode(out.Bytes(), FormatWebP)
	if err != nil || pic.Bounds().Dx() != 48 {
		t.Fatalf("decode stdout: %v", err)
	}

	// Without --format, standard output keeps the input's format.
	out.Reset()
	o.OutputFormat = ""
	o.Stdin = bytes.NewReader(readFixture(t, "ref.jpg"))
	if _, err := Process(Stdio, Stdio, o); err != nil {
		t.Fatal(err)
	}
	if f, _ := sniffFormat(out.Bytes()); f != FormatJPEG {
		t.Errorf("stdout format %v, want jpeg", f)
	}

	o.Stdin = strings.NewReader("")
	if _, err := Process(Stdio, filepath.Join(t.TempDir(), "x.png"), o); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("empty stdin: %v", err)
	}
	o.Stdin = strings.NewReader("not an image at all")
	if _, err := Process(Stdio, filepath.Join(t.TempDir(), "x.png"), o); err == nil || !strings.Contains(err.Error(), "standard input") {
		t.Errorf("garbage stdin: %v", err)
	}
	if heicSupported {
		o.Stdin = bytes.NewReader(readFixture(t, "ref.heic"))
		if _, err := Process(Stdio, Stdio, o); err == nil || !strings.Contains(err.Error(), "--format") {
			t.Errorf("HEIC to stdout without --format: %v", err)
		}
	}
}

func TestURLInput(t *testing.T) {
	png := readFixture(t, "ref.png")
	var gotUA atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA.Store(r.Header.Get("User-Agent"))
		switch r.URL.Path {
		case "/img/ref.png", "/noext":
			w.Write(png)
		case "/garbage.png":
			w.Write([]byte("<html>not an image</html>"))
		case "/slow.png":
			time.Sleep(300 * time.Millisecond)
			w.Write(png)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	UserAgent = "pixr/test"
	defer func() { UserAgent = "pixr" }()
	out, res := process(t, srv.URL+"/img/ref.png?x=1", "u.jpg", opts(func(o *ProcessOptions) { o.Width = 48 }))
	if res.Width != 48 || sniffFile(t, out) != FormatJPEG {
		t.Errorf("URL input: %+v", res)
	}
	if ua := gotUA.Load(); ua != "pixr/test" {
		t.Errorf("User-Agent = %v", ua)
	}
	if _, err := Load(srv.URL+"/noext", nil); err != nil {
		t.Errorf("sniffed URL without extension: %v", err)
	}

	for path, want := range map[string]string{
		"/missing.png": "404",
		"/garbage.png": "failed to decode",
	} {
		if _, err := Load(srv.URL+path, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", path, err, want)
		}
	}

	old := HTTPTimeout
	HTTPTimeout = 50 * time.Millisecond
	_, err := Load(srv.URL+"/slow.png", nil)
	HTTPTimeout = old
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("slow URL: err = %v", err)
	}

	oldMax := MaxInputBytes
	MaxInputBytes = 100
	_, err = Load(srv.URL+"/img/ref.png", nil)
	MaxInputBytes = oldMax
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("oversized URL: err = %v", err)
	}
}

func TestSourceName(t *testing.T) {
	for in, want := range map[string]string{
		"photos/a.jpg":                     "photos/a.jpg",
		"https://x.test/a/b/c.webp?size=2": "c.webp",
		"HTTP://x.test/":                   "image",
		"https://x.test":                   "image",
		"https://x.test/dir/%E2%9C%93.png": "✓.png",
	} {
		if got := SourceName(in); got != want {
			t.Errorf("SourceName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInspect(t *testing.T) {
	info, err := Inspect(fixture("ref.png"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if info.Format != FormatPNG || info.Width != 96 || info.Height != 64 || info.Frames != 1 || info.Transparent || info.ICCBytes != 0 || info.Bytes != len(readFixture(t, "ref.png")) {
		t.Errorf("ref.png: %+v", info)
	}
	if info, _ := Inspect(fixture("ref_alpha.png"), nil); info == nil || !info.Transparent {
		t.Errorf("ref_alpha.png should be transparent: %+v", info)
	}
	info, err = Inspect(fixture("anim.gif"), nil)
	if err != nil || info.Frames != 3 || info.DurationMS != 900 || info.Loops != 0 {
		t.Errorf("anim.gif: %+v, %v", info, err)
	}
	info, err = Inspect(fixture("rot6.jpg"), nil)
	// rot6.jpg stores the reference rotated, with an EXIF tag that turns it back.
	if err != nil || info.Width != 96 || info.Height != 64 {
		t.Errorf("rot6.jpg should report the displayed (upright) size: %+v, %v", info, err)
	}
	for _, name := range []string{"icc.jpg", "icc.png"} {
		info, err := Inspect(fixture(name), nil)
		if err != nil || info.ICCBytes != len(readFixture(t, "icc.bin")) || info.ColorProfile == "" || strings.Contains(info.ColorProfile, "no description") {
			t.Errorf("%s: %+v, %v", name, info, err)
		}
	}
	info, err = Inspect(Stdio, bytes.NewReader(readFixture(t, "ref.webp")))
	if err != nil || info.Format != FormatWebP || info.Source != Stdio {
		t.Errorf("stdin: %+v, %v", info, err)
	}
	if _, err := Inspect(fixture("missing.png"), nil); err == nil {
		t.Errorf("missing file accepted")
	}
}

// iccWith builds a minimal ICC profile with one 'desc' tag.
func iccWith(tag []byte) []byte {
	b := make([]byte, 132+12)
	binary.BigEndian.PutUint32(b[128:], 1)
	copy(b[132:], "desc")
	binary.BigEndian.PutUint32(b[136:], uint32(len(b)))
	binary.BigEndian.PutUint32(b[140:], uint32(len(tag)))
	return append(b, tag...)
}

func TestICCDescription(t *testing.T) {
	v2 := append([]byte("desc\x00\x00\x00\x00\x00\x00\x00\x0aDisplay P3"), make([]byte, 70)...)
	if got := iccDescription(iccWith(v2)); got != "Display P3" {
		t.Errorf("v2 desc = %q", got)
	}
	text := utf16.Encode([]rune("Adobe RGB (1998)"))
	mluc := []byte("mluc\x00\x00\x00\x00")
	mluc = binary.BigEndian.AppendUint32(mluc, 1)  // records
	mluc = binary.BigEndian.AppendUint32(mluc, 12) // record size
	mluc = append(mluc, "enUS"...)
	mluc = binary.BigEndian.AppendUint32(mluc, uint32(2*len(text)))
	mluc = binary.BigEndian.AppendUint32(mluc, 28)
	for _, u := range text {
		mluc = binary.BigEndian.AppendUint16(mluc, u)
	}
	if got := iccDescription(iccWith(mluc)); got != "Adobe RGB (1998)" {
		t.Errorf("v4 mluc = %q", got)
	}
	// Truncated or corrupt profiles must not panic.
	for _, bad := range [][]byte{nil, make([]byte, 131), iccWith([]byte("desc"))[:150], iccWith([]byte("xxxx\x00\x00\x00\x00\xff\xff\xff\xff"))} {
		_ = iccDescription(bad)
	}
	corrupt := iccWith(v2)
	binary.BigEndian.PutUint32(corrupt[136:], 0xfffffff0)
	if got := iccDescription(corrupt); got != "" {
		t.Errorf("out-of-range tag offset: %q", got)
	}
}

func TestFormatBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 999: "999 B", 1000: "1 KB", 1500: "1.5 KB", 300000: "300 KB", 2_500_000: "2.5 MB", 3e9: "3 GB"} {
		if got := FormatBytes(n); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
