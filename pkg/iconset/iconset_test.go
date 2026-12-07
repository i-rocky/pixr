package iconset

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/disintegration/imaging"
	ico "github.com/sergeymakinen/go-ico"

	pimage "github.com/i-rocky/pixr/pkg/image"
)

var (
	red   = color.NRGBA{220, 40, 40, 255}
	navy  = color.NRGBA{30, 30, 46, 255}
	white = color.NRGBA{255, 255, 255, 255}
)

// logo is a red disc on a transparent square: artwork with transparency.
func logo(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	r := float64(size) * 0.45
	c := float64(size) / 2
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if math.Hypot(float64(x)+0.5-c, float64(y)+0.5-c) <= r {
				img.SetNRGBA(x, y, red)
			}
		}
	}
	return img
}

// art is an opaque square: a horizontal gradient so placement is measurable.
func art(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			v := uint8(x * 255 / (size - 1))
			img.SetNRGBA(x, y, color.NRGBA{v, 80, 255 - v, 255})
		}
	}
	return img
}

func generate(t *testing.T, src image.Image, o Options) (string, *Report) {
	t.Helper()
	dir := t.TempDir()
	if o.Padding == 0 && o.MacOSShape == "" {
		o.Padding = -1
	}
	rep, err := Generate(src, dir, o)
	if err != nil {
		t.Fatal(err)
	}
	return dir, rep
}

func listFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	return files
}

func readPNG(t *testing.T, path string) *image.NRGBA {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return imaging.Clone(img)
}

func at(img *image.NRGBA, x, y int) color.NRGBA { return img.NRGBAAt(x, y) }

func near(a, b color.NRGBA, tol int) bool {
	d := func(x, y uint8) bool { return math.Abs(float64(x)-float64(y)) <= float64(tol) }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && d(a.A, b.A)
}

// contentBox is the bounding box of pixels for which keep is true.
func contentBox(img *image.NRGBA, keep func(color.NRGBA) bool) image.Rectangle {
	b := img.Bounds()
	r := image.Rectangle{}
	first := true
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if keep(img.NRGBAAt(x, y)) {
				p := image.Rect(x, y, x+1, y+1)
				if first {
					r, first = p, false
				} else {
					r = r.Union(p)
				}
			}
		}
	}
	return r
}

func isRed(c color.NRGBA) bool { return c.A > 128 && c.R > 150 && c.G < 120 }

// checkCentered asserts that the red disc of the logo spans fraction of the
// icon (within 2%), centered.
func checkCentered(t *testing.T, name string, img *image.NRGBA, fraction float64) {
	t.Helper()
	size := img.Bounds().Dx()
	box := contentBox(img, isRed)
	want := 0.9 * fraction * float64(size) // the disc is 90% of the logo
	if math.Abs(float64(box.Dx())-want) > 0.02*float64(size)+1 || math.Abs(float64(box.Dy())-want) > 0.02*float64(size)+1 {
		t.Errorf("%s: logo spans %v, want about %.0f px of %d", name, box.Size(), want, size)
	}
	cx, cy := float64(box.Min.X+box.Max.X)/2, float64(box.Min.Y+box.Max.Y)/2
	if math.Abs(cx-float64(size)/2) > 1.5 || math.Abs(cy-float64(size)/2) > 1.5 {
		t.Errorf("%s: logo centered at (%.1f, %.1f), want (%d, %d)", name, cx, cy, size/2, size/2)
	}
}

var expectedFiles = func(name string, transparent bool) []string {
	files := []string{
		"ios/AppIcon.appiconset/AppIcon-1024.png",
		"ios/AppIcon.appiconset/Contents.json",
		"macos/AppIcon.icns",
		"macos/AppIcon.appiconset/Contents.json",
		"icon-composer/AppIcon.icon/icon.json",
		"icon-composer/AppIcon.icon/Assets/AppIcon.png",
		"android/res/mipmap-anydpi-v26/ic_launcher.xml",
		"android/res/mipmap-anydpi-v26/ic_launcher_round.xml",
		"android/play-store-512.png",
		"windows/" + name + ".ico",
		"web/favicon.ico", "web/icon-192.png", "web/icon-512.png", "web/icon-maskable-512.png",
		"web/apple-touch-icon.png", "web/site.webmanifest", "web/head.html",
	}
	for _, pt := range []int{16, 32, 128, 256, 512} {
		files = append(files, fmt.Sprintf("macos/AppIcon.appiconset/icon_%dx%d.png", pt, pt),
			fmt.Sprintf("macos/AppIcon.appiconset/icon_%dx%d@2x.png", pt, pt))
	}
	for _, d := range []string{"mdpi", "hdpi", "xhdpi", "xxhdpi", "xxxhdpi"} {
		dir := "android/res/mipmap-" + d + "/"
		files = append(files, dir+"ic_launcher.png", dir+"ic_launcher_round.png", dir+"ic_launcher_foreground.png")
		if transparent {
			files = append(files, dir+"ic_launcher_monochrome.png")
		} else {
			files = append(files, dir+"ic_launcher_background.png")
		}
	}
	if transparent {
		files = append(files, "android/res/values/ic_launcher_background.xml")
	}
	for _, s := range []int{16, 22, 24, 32, 48, 64, 128, 256, 512} {
		files = append(files, fmt.Sprintf("linux/hicolor/%dx%d/apps/%s.png", s, s, name))
	}
	sort.Strings(files)
	return files
}

func TestGenerateFileSets(t *testing.T) {
	for _, tc := range []struct {
		name        string
		src         image.Image
		transparent bool
	}{{"logo", logo(1024), true}, {"art", art(1024), false}} {
		t.Run(tc.name, func(t *testing.T) {
			dir, rep := generate(t, tc.src, Options{Name: "My App!"})
			got := listFiles(t, dir)
			want := expectedFiles("my-app", tc.transparent)
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("files differ:\n got: %v\nwant: %v", got, want)
			}
			if rep.Files != len(want) {
				t.Errorf("report counts %d files, %d written", rep.Files, len(want))
			}
			if len(rep.Sorted()) != len(AllPlatforms) {
				t.Errorf("report covers %v", rep.Sorted())
			}
			checkPNGSizes(t, dir)
			checkAppleCatalogs(t, dir)
			checkIconComposer(t, dir, tc.transparent)
			checkAndroid(t, dir, tc.transparent)
			checkICO(t, filepath.Join(dir, "windows", "my-app.ico"), []int{16, 20, 24, 32, 40, 48, 64, 256})
			checkICO(t, filepath.Join(dir, "web", "favicon.ico"), []int{16, 32, 48})
			checkWeb(t, dir)
			checkICNS(t, filepath.Join(dir, "macos", "AppIcon.icns"))
		})
	}
}

var sizeInName = regexp.MustCompile(`(\d+)x(\d+)(@2x)?\.png$|-(\d+)\.png$`)

// checkPNGSizes checks every PNG whose size is implied by its name or folder.
func checkPNGSizes(t *testing.T, dir string) {
	t.Helper()
	density := map[string]float64{"mdpi": 1, "hdpi": 1.5, "xhdpi": 2, "xxhdpi": 3, "xxxhdpi": 4}
	for _, f := range listFiles(t, dir) {
		if !strings.HasSuffix(f, ".png") {
			continue
		}
		img := readPNG(t, filepath.Join(dir, f))
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		if w != h {
			t.Errorf("%s is %dx%d, not square", f, w, h)
		}
		want := 0
		switch {
		case strings.HasPrefix(f, "linux/hicolor/"):
			want, _ = strconv.Atoi(strings.Split(strings.Split(f, "/")[2], "x")[0])
		case strings.Contains(f, "/mipmap-"):
			d := density[strings.TrimPrefix(strings.Split(f, "/")[2], "mipmap-")]
			base := 108.0
			if strings.HasSuffix(f, "/ic_launcher.png") || strings.HasSuffix(f, "/ic_launcher_round.png") {
				base = 48
			}
			want = int(base * d)
		case strings.HasSuffix(f, "apple-touch-icon.png"):
			want = 180
		default:
			if m := sizeInName.FindStringSubmatch(f); m != nil {
				if m[4] != "" {
					want, _ = strconv.Atoi(m[4])
				} else {
					want, _ = strconv.Atoi(m[1])
					if m[3] != "" {
						want *= 2
					}
				}
			}
		}
		if want != 0 && w != want {
			t.Errorf("%s is %dpx, want %d", f, w, want)
		}
	}
}

type catalogFile struct {
	Images []struct {
		Filename, Idiom, Platform, Scale, Size string
	}
	Info struct {
		Author  string
		Version int
	}
}

func checkAppleCatalogs(t *testing.T, dir string) {
	t.Helper()
	for _, set := range []string{"ios/AppIcon.appiconset", "macos/AppIcon.appiconset"} {
		var c catalogFile
		data, err := os.ReadFile(filepath.Join(dir, set, "Contents.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &c); err != nil {
			t.Fatalf("%s: %v", set, err)
		}
		if c.Info.Author != "xcode" || c.Info.Version != 1 || len(c.Images) == 0 {
			t.Errorf("%s: %+v", set, c)
		}
		for _, im := range c.Images {
			pt, err := strconv.ParseFloat(strings.Split(im.Size, "x")[0], 64)
			if err != nil {
				t.Errorf("%s: bad size %q", set, im.Size)
				continue
			}
			scale := 1.0
			if im.Scale != "" {
				scale, _ = strconv.ParseFloat(strings.TrimSuffix(im.Scale, "x"), 64)
			}
			img := readPNG(t, filepath.Join(dir, set, im.Filename))
			if got := float64(img.Bounds().Dx()); got != pt*scale {
				t.Errorf("%s/%s is %.0fpx, catalog says %s @%s", set, im.Filename, got, im.Size, im.Scale)
			}
			if strings.HasPrefix(set, "ios") && (im.Idiom != "universal" || im.Platform != "ios" || im.Size != "1024x1024") {
				t.Errorf("iOS entry %+v", im)
			}
			if strings.HasPrefix(set, "macos") && im.Idiom != "mac" {
				t.Errorf("macOS entry %+v", im)
			}
		}
	}
	if !pimage.IsOpaque(readPNG(t, filepath.Join(dir, "ios/AppIcon.appiconset/AppIcon-1024.png"))) {
		t.Errorf("the iOS icon must be opaque (App Store rejects transparency)")
	}
}

func checkIconComposer(t *testing.T, dir string, transparent bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "icon-composer/AppIcon.icon/icon.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Fill   any `json:"fill"`
		Groups []struct {
			Layers []struct {
				Glass     bool   `json:"glass"`
				ImageName string `json:"image-name"`
				Name      string `json:"name"`
			} `json:"layers"`
			Shadow       struct{ Kind string }  `json:"shadow"`
			Translucency struct{ Enabled bool } `json:"translucency"`
		} `json:"groups"`
		SupportedPlatforms struct {
			Circles []string `json:"circles"`
			Squares string   `json:"squares"`
		} `json:"supported-platforms"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Groups) != 1 || len(doc.Groups[0].Layers) != 1 {
		t.Fatalf("icon.json groups: %+v", doc.Groups)
	}
	layer := doc.Groups[0].Layers[0]
	if layer.Glass != transparent {
		t.Errorf("glass = %v, want %v (Liquid Glass only for artwork with transparency)", layer.Glass, transparent)
	}
	if doc.Groups[0].Shadow.Kind != "neutral" || doc.SupportedPlatforms.Squares != "shared" {
		t.Errorf("icon.json: %s", data)
	}
	img := readPNG(t, filepath.Join(dir, "icon-composer/AppIcon.icon/Assets", layer.ImageName))
	if img.Bounds().Dx() != 1024 {
		t.Errorf("Icon Composer layer is %v, want 1024", img.Bounds().Size())
	}
}

type adaptiveIcon struct {
	XMLName    xml.Name `xml:"adaptive-icon"`
	Background struct {
		Drawable string `xml:"drawable,attr"`
	} `xml:"background"`
	Foreground struct {
		Drawable string `xml:"drawable,attr"`
	} `xml:"foreground"`
	Monochrome *struct {
		Drawable string `xml:"drawable,attr"`
	} `xml:"monochrome"`
}

func checkAndroid(t *testing.T, dir string, transparent bool) {
	t.Helper()
	res := filepath.Join(dir, "android", "res")
	resolve := func(ref string) {
		t.Helper()
		kind, name, ok := strings.Cut(strings.TrimPrefix(ref, "@"), "/")
		if !ok {
			t.Errorf("bad resource reference %q", ref)
			return
		}
		switch kind {
		case "mipmap":
			for _, d := range []string{"mdpi", "hdpi", "xhdpi", "xxhdpi", "xxxhdpi"} {
				if _, err := os.Stat(filepath.Join(res, "mipmap-"+d, name+".png")); err != nil {
					t.Errorf("%s: %v", ref, err)
				}
			}
		case "color":
			data, err := os.ReadFile(filepath.Join(res, "values", name+".xml"))
			if err != nil || !strings.Contains(string(data), `name="`+name+`"`) {
				t.Errorf("%s: %v", ref, err)
			}
		default:
			t.Errorf("unexpected resource type in %q", ref)
		}
	}
	for _, name := range []string{"ic_launcher.xml", "ic_launcher_round.xml"} {
		data, err := os.ReadFile(filepath.Join(res, "mipmap-anydpi-v26", name))
		if err != nil {
			t.Fatal(err)
		}
		var a adaptiveIcon
		if err := xml.Unmarshal(data, &a); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		resolve(a.Background.Drawable)
		resolve(a.Foreground.Drawable)
		if (a.Monochrome != nil) != transparent {
			t.Errorf("%s: monochrome layer present = %v, want %v", name, a.Monochrome != nil, transparent)
		}
		if a.Monochrome != nil {
			resolve(a.Monochrome.Drawable)
		}
	}
	play := readPNG(t, filepath.Join(dir, "android", "play-store-512.png"))
	if !pimage.IsOpaque(play) {
		t.Errorf("the Play Store icon must be a full opaque square")
	}
	// Legacy icons: corners outside the shape are transparent, the middle is not.
	for _, name := range []string{"ic_launcher.png", "ic_launcher_round.png"} {
		img := readPNG(t, filepath.Join(res, "mipmap-xxxhdpi", name))
		if at(img, 0, 0).A != 0 || at(img, 96, 96).A != 255 {
			t.Errorf("%s: corner %v, center %v", name, at(img, 0, 0), at(img, 96, 96))
		}
	}
	round := readPNG(t, filepath.Join(res, "mipmap-xxxhdpi", "ic_launcher_round.png"))
	if at(round, 20, 20).A != 0 {
		t.Errorf("round legacy icon should be transparent near the corner: %v", at(round, 20, 20))
	}
}

func checkICO(t *testing.T, path string, sizes []int) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	imgs, err := ico.DecodeAll(f)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	var got []int
	for _, img := range imgs {
		if img.Bounds().Dx() != img.Bounds().Dy() {
			t.Errorf("%s: non-square entry %v", path, img.Bounds())
		}
		got = append(got, img.Bounds().Dx())
	}
	sort.Ints(got)
	if fmt.Sprint(got) != fmt.Sprint(sizes) {
		t.Errorf("%s holds %v, want %v", path, got, sizes)
	}
}

func checkICNS(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pic, err := pimage.Decode(data, pimage.FormatICNS)
	if err != nil || pic.Bounds().Dx() != 1024 {
		t.Errorf("%s: %v", path, err)
	}
	if n := bytes.Count(data, []byte("\x89PNG")); n != 11 {
		t.Errorf("%s holds %d PNG entries, want all 11 slots", path, n)
	}
}

func checkWeb(t *testing.T, dir string) {
	t.Helper()
	var m struct {
		Name  string `json:"name"`
		Icons []struct {
			Src, Sizes, Type, Purpose string
		} `json:"icons"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "web", "site.webmanifest"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m.Name != "my-app" || len(m.Icons) != 3 {
		t.Errorf("manifest: %s", data)
	}
	maskable := 0
	for _, icon := range m.Icons {
		img := readPNG(t, filepath.Join(dir, "web", strings.TrimPrefix(icon.Src, "/")))
		if fmt.Sprintf("%dx%d", img.Bounds().Dx(), img.Bounds().Dy()) != icon.Sizes || icon.Type != "image/png" {
			t.Errorf("manifest icon %+v is %v", icon, img.Bounds().Size())
		}
		if icon.Purpose == "maskable" {
			maskable++
			if !pimage.IsOpaque(img) {
				t.Errorf("maskable icon must be opaque")
			}
		}
	}
	if maskable != 1 {
		t.Errorf("%d maskable icons", maskable)
	}
	head, _ := os.ReadFile(filepath.Join(dir, "web", "head.html"))
	for _, ref := range []string{"/favicon.ico", "/apple-touch-icon.png", "/site.webmanifest"} {
		if !strings.Contains(string(head), ref) {
			t.Errorf("head.html lacks %s", ref)
		}
	}
	if !pimage.IsOpaque(readPNG(t, filepath.Join(dir, "web", "apple-touch-icon.png"))) {
		t.Errorf("apple-touch-icon must be opaque")
	}
}

// A logo (artwork with transparency) gets the background and 10% padding
// where the platform needs an opaque icon, and keeps its transparency where
// the platform allows it.
func TestLogoPlacement(t *testing.T) {
	dir, rep := generate(t, logo(1024), Options{Background: &navy})
	if len(rep.Warnings) != 0 {
		t.Errorf("warnings: %v", rep.Warnings)
	}
	ios := readPNG(t, filepath.Join(dir, "ios/AppIcon.appiconset/AppIcon-1024.png"))
	if !near(at(ios, 2, 2), navy, 1) {
		t.Errorf("iOS background %v, want %v", at(ios, 2, 2), navy)
	}
	checkCentered(t, "ios", ios, 0.8)
	checkCentered(t, "maskable", readPNG(t, filepath.Join(dir, "web/icon-maskable-512.png")), 0.8)
	checkCentered(t, "apple-touch", readPNG(t, filepath.Join(dir, "web/apple-touch-icon.png")), 0.8)

	// Android: the logo sits in the 72dp viewport of the 108dp layer, padded.
	fg := readPNG(t, filepath.Join(dir, "android/res/mipmap-xxxhdpi/ic_launcher_foreground.png"))
	checkCentered(t, "android foreground", fg, 0.8*72.0/108.0)
	if at(fg, 2, 2).A != 0 {
		t.Errorf("foreground layer should be transparent outside the logo")
	}
	mono := readPNG(t, filepath.Join(dir, "android/res/mipmap-xxxhdpi/ic_launcher_monochrome.png"))
	if c := at(mono, 216, 216); c.A != 255 || c.R != 255 || c.G != 255 || c.B != 255 || at(mono, 2, 2).A != 0 {
		t.Errorf("monochrome layer should be a white silhouette: center %v corner %v", c, at(mono, 2, 2))
	}
	colors, _ := os.ReadFile(filepath.Join(dir, "android/res/values/ic_launcher_background.xml"))
	if !strings.Contains(string(colors), "#1E1E2E") {
		t.Errorf("background color resource: %s", colors)
	}
	play := readPNG(t, filepath.Join(dir, "android/play-store-512.png"))
	checkCentered(t, "play store", play, 0.8)

	// Linux, Windows and the plain web icons keep the logo as it is.
	linux := readPNG(t, filepath.Join(dir, "linux/hicolor/512x512/apps/app.png"))
	if at(linux, 2, 2).A != 0 {
		t.Errorf("Linux icon should keep its transparency")
	}
	checkCentered(t, "linux", linux, 1)
	checkCentered(t, "web 512", readPNG(t, filepath.Join(dir, "web/icon-512.png")), 1)

	// With a background, macOS gets the squircle on the grid; the Icon
	// Composer document gets the background as a solid fill.
	mac := readPNG(t, filepath.Join(dir, "macos/AppIcon.appiconset/icon_512x512@2x.png"))
	if at(mac, 2, 2).A != 0 || at(mac, 110, 110).A > 40 || !near(at(mac, 150, 512), navy, 2) {
		t.Errorf("macOS squircle: corner %v, body corner %v, body edge %v", at(mac, 2, 2), at(mac, 110, 110), at(mac, 150, 512))
	}
	doc, _ := os.ReadFile(filepath.Join(dir, "icon-composer/AppIcon.icon/icon.json"))
	if !strings.Contains(string(doc), `"solid": "srgb:0.11765,0.11765,0.18039,1.00000"`) {
		t.Errorf("icon.json fill: %s", doc)
	}
}

// Without --bg, opaque-only icons fall back to white, with a warning; macOS
// keeps the logo's own outline, sized to the macOS grid.
func TestLogoWithoutBackground(t *testing.T) {
	dir, rep := generate(t, logo(1024), Options{})
	if len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "--bg") {
		t.Errorf("warnings: %v", rep.Warnings)
	}
	if c := at(readPNG(t, filepath.Join(dir, "ios/AppIcon.appiconset/AppIcon-1024.png")), 2, 2); !near(c, white, 0) {
		t.Errorf("iOS background %v, want white", c)
	}
	mac := readPNG(t, filepath.Join(dir, "macos/AppIcon.appiconset/icon_512x512@2x.png"))
	checkCentered(t, "macOS", mac, 824.0/1024)
	if at(mac, 2, 2).A != 0 {
		t.Errorf("macOS icon should stay transparent around the logo")
	}
	doc, _ := os.ReadFile(filepath.Join(dir, "icon-composer/AppIcon.icon/icon.json"))
	if !strings.Contains(string(doc), `"fill": "automatic"`) {
		t.Errorf("icon.json fill: %s", doc)
	}
}

// Opaque artwork is used edge to edge; macOS gets it masked to the squircle;
// Android uses it as the background layer with its edges extended.
func TestOpaqueArtPlacement(t *testing.T) {
	src := art(1024)
	dir, rep := generate(t, src, Options{})
	if len(rep.Warnings) != 0 {
		t.Errorf("warnings: %v", rep.Warnings)
	}
	ios := readPNG(t, filepath.Join(dir, "ios/AppIcon.appiconset/AppIcon-1024.png"))
	for _, x := range []int{0, 300, 1023} {
		if !near(at(ios, x, 500), src.NRGBAAt(x, 500), 3) {
			t.Errorf("iOS pixel %d = %v, want %v (edge to edge)", x, at(ios, x, 500), src.NRGBAAt(x, 500))
		}
	}
	mac := readPNG(t, filepath.Join(dir, "macos/AppIcon.appiconset/icon_512x512@2x.png"))
	if at(mac, 2, 2).A != 0 || at(mac, 512, 512).A != 255 || at(mac, 105, 105).A > 40 {
		t.Errorf("macOS squircle: corner %v, center %v, body corner %v", at(mac, 2, 2), at(mac, 512, 512), at(mac, 105, 105))
	}
	// The artwork's left edge lands at the body's left edge.
	if c := at(mac, 104, 512); !near(c, src.NRGBAAt(2, 512), 12) {
		t.Errorf("macOS body edge %v, want the artwork's edge %v", c, src.NRGBAAt(2, 512))
	}

	bg := readPNG(t, filepath.Join(dir, "android/res/mipmap-xxxhdpi/ic_launcher_background.png"))
	fg := readPNG(t, filepath.Join(dir, "android/res/mipmap-xxxhdpi/ic_launcher_foreground.png"))
	if !pimage.IsOpaque(bg) || contentBox(fg, func(c color.NRGBA) bool { return c.A > 0 }) != (image.Rectangle{}) {
		t.Errorf("opaque artwork should be an opaque background layer under an empty foreground")
	}
	// The 72dp viewport (288px at xxxhdpi, from 72 to 360) holds the whole artwork.
	if c := at(bg, 73, 216); !near(c, src.NRGBAAt(4, 512), 12) {
		t.Errorf("viewport left edge %v, want %v", c, src.NRGBAAt(4, 512))
	}
	if c, edge := at(bg, 10, 216), at(bg, 72, 216); !near(c, edge, 3) {
		t.Errorf("margin %v should repeat the edge %v", c, edge)
	}
	doc, _ := os.ReadFile(filepath.Join(dir, "icon-composer/AppIcon.icon/icon.json"))
	if !strings.Contains(string(doc), `"glass": false`) {
		t.Errorf("icon.json: %s", doc)
	}
}

func TestPaddingAndShapeOptions(t *testing.T) {
	dir, _ := generate(t, logo(1024), Options{Padding: 0.25, Background: &navy, Platforms: []Platform{IOS, Linux, MacOS}, MacOSShape: ShapeNone})
	checkCentered(t, "ios 25%", readPNG(t, filepath.Join(dir, "ios/AppIcon.appiconset/AppIcon-1024.png")), 0.5)
	checkCentered(t, "linux 25%", readPNG(t, filepath.Join(dir, "linux/hicolor/512x512/apps/app.png")), 0.5)
	checkCentered(t, "macos none 25%", readPNG(t, filepath.Join(dir, "macos/AppIcon.appiconset/icon_512x512@2x.png")), 0.5)
	if _, err := os.Stat(filepath.Join(dir, "android")); !os.IsNotExist(err) {
		t.Errorf("android was generated without being requested")
	}

	dir, _ = generate(t, art(1024), Options{Padding: -1, Platforms: []Platform{MacOS}, MacOSShape: ShapeNone})
	if !pimage.IsOpaque(readPNG(t, filepath.Join(dir, "macos/AppIcon.appiconset/icon_512x512@2x.png"))) {
		t.Errorf("shape none should keep opaque artwork as it is")
	}
	dir, _ = generate(t, logo(1024), Options{Padding: -1, Platforms: []Platform{MacOS}, MacOSShape: ShapeSquircle})
	mac := readPNG(t, filepath.Join(dir, "macos/AppIcon.appiconset/icon_512x512@2x.png"))
	if !near(at(mac, 150, 512), white, 2) {
		t.Errorf("forced squircle should fill the body with the background: %v", at(mac, 150, 512))
	}

	for _, bad := range []Options{{Padding: 0.5}, {Padding: -1, MacOSShape: "circle"}} {
		if _, err := Generate(logo(64), t.TempDir(), bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestInputWarnings(t *testing.T) {
	// Non-square input is centered on a transparent square.
	wide := imaging.New(400, 200, red)
	dir, rep := generate(t, wide, Options{Platforms: []Platform{Linux}})
	joined := strings.Join(rep.Warnings, "\n")
	if !strings.Contains(joined, "not square") || !strings.Contains(joined, "scaled up") {
		t.Errorf("warnings: %v", rep.Warnings)
	}
	img := readPNG(t, filepath.Join(dir, "linux/hicolor/256x256/apps/app.png"))
	box := contentBox(img, func(c color.NRGBA) bool { return c.A > 128 })
	if box != image.Rect(0, 64, 256, 192) {
		t.Errorf("wide input placed at %v", box)
	}
	_, rep = generate(t, logo(1024), Options{Platforms: []Platform{Linux}})
	if len(rep.Warnings) != 0 {
		t.Errorf("a 1024 square should not warn: %v", rep.Warnings)
	}
}

func TestParsePlatforms(t *testing.T) {
	for in, want := range map[string]string{
		"":                     "[ios macos icon-composer android windows linux web]",
		"all":                  "[ios macos icon-composer android windows linux web]",
		"web, ios":             "[ios web]",
		"MAC,win,favicon,icon": "[macos icon-composer windows web]",
		"android,android":      "[android]",
	} {
		got, err := ParsePlatforms(in)
		if err != nil || fmt.Sprint(got) != want {
			t.Errorf("ParsePlatforms(%q) = %v, %v; want %s", in, got, err, want)
		}
	}
	if _, err := ParsePlatforms("ios,tvos"); err == nil {
		t.Errorf("unknown platform accepted")
	}
}

func TestSanitizeName(t *testing.T) {
	for in, want := range map[string]string{"My App!": "my-app", "": "app", "...": "app", "logo_v2.final": "logo_v2.final", " Ünïcode ": "n-code"} {
		if got := SanitizeName(in); got != want {
			t.Errorf("SanitizeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func area(m *image.Alpha) float64 {
	var sum float64
	for _, v := range m.Pix {
		sum += float64(v) / 255
	}
	return sum
}

func TestShapeAreas(t *testing.T) {
	const s = 400.0
	tests := []struct {
		name string
		mask *image.Alpha
		want float64
	}{
		{"circle", coverageMask(int(s), circle(0, 0, s)), math.Pi * s * s / 4},
		{"rounded square", coverageMask(int(s), roundedSquare(0, 0, s, 40)), s*s - (4-math.Pi)*40*40},
		// Area of |x|^5 + |y|^5 <= r^5: 4 r^2 Γ(1.2)^2 / Γ(1.4).
		{"squircle", coverageMask(int(s), squircle(0, 0, s)), 4 * (s / 2) * (s / 2) * math.Gamma(1.2) * math.Gamma(1.2) / math.Gamma(1.4)},
	}
	for _, tt := range tests {
		if got := area(tt.mask); math.Abs(got-tt.want)/tt.want > 0.002 {
			t.Errorf("%s area %.0f, want %.0f", tt.name, got, tt.want)
		}
	}
	// Edges are anti-aliased: some pixels are partly covered.
	partial := 0
	for _, v := range coverageMask(64, circle(0, 0, 64)).Pix {
		if v > 0 && v < 255 {
			partial++
		}
	}
	if partial < 50 {
		t.Errorf("only %d anti-aliased edge pixels", partial)
	}
}

func TestExtendEdges(t *testing.T) {
	src := art(10)
	out := extendEdges(src, 30)
	for _, tc := range [][4]int{{0, 0, 0, 0}, {29, 29, 9, 9}, {15, 0, 5, 0}, {0, 15, 0, 5}, {12, 12, 2, 2}} {
		if got, want := out.NRGBAAt(tc[0], tc[1]), src.NRGBAAt(tc[2], tc[3]); got != want {
			t.Errorf("(%d,%d) = %v, want source (%d,%d) %v", tc[0], tc[1], got, tc[2], tc[3], want)
		}
	}
}

func TestOutputIsDeterministic(t *testing.T) {
	a, _ := generate(t, logo(256), Options{Platforms: []Platform{IOS, Android}})
	b, _ := generate(t, logo(256), Options{Platforms: []Platform{IOS, Android}})
	for _, f := range listFiles(t, a) {
		x, _ := os.ReadFile(filepath.Join(a, f))
		y, _ := os.ReadFile(filepath.Join(b, f))
		if !bytes.Equal(x, y) {
			t.Errorf("%s differs between runs", f)
		}
	}
}
