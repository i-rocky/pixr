// Package iconset turns one image into the app icon files each platform
// expects: an Xcode asset catalog and Icon Composer file for Apple
// platforms, Android launcher resources, Windows .ico, a Linux hicolor tree
// and web favicons.
package iconset

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/disintegration/imaging"
	"github.com/jackmordaunt/icns"
	ico "github.com/sergeymakinen/go-ico"

	pimage "github.com/i-rocky/pixr/pkg/image"
)

// Platform is an icon target.
type Platform string

const (
	IOS          Platform = "ios"
	MacOS        Platform = "macos"
	IconComposer Platform = "icon-composer"
	Android      Platform = "android"
	Windows      Platform = "windows"
	Linux        Platform = "linux"
	Web          Platform = "web"
)

// AllPlatforms lists every platform in output order.
var AllPlatforms = []Platform{IOS, MacOS, IconComposer, Android, Windows, Linux, Web}

// ParsePlatforms parses a comma-separated platform list; "all" (or "")
// selects every platform.
func ParsePlatforms(s string) ([]Platform, error) {
	seen := map[Platform]bool{}
	for _, part := range strings.Split(s, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		switch p {
		case "", "all":
			for _, a := range AllPlatforms {
				seen[a] = true
			}
			continue
		case "mac", "osx":
			p = string(MacOS)
		case "icon", "iconcomposer", "icon_composer", "liquid-glass":
			p = string(IconComposer)
		case "win":
			p = string(Windows)
		case "favicon":
			p = string(Web)
		}
		known := false
		for _, a := range AllPlatforms {
			if Platform(p) == a {
				known = true
			}
		}
		if !known {
			return nil, fmt.Errorf("unknown platform: %s (expected ios, macos, icon-composer, android, windows, linux, web or all)", part)
		}
		seen[Platform(p)] = true
	}
	var out []Platform
	for _, a := range AllPlatforms {
		if seen[a] {
			out = append(out, a)
		}
	}
	return out, nil
}

// Shape is how the macOS icon is shaped.
type Shape string

const (
	// ShapeAuto shapes opaque artwork (or any artwork given a background) as a
	// macOS squircle; artwork with transparency keeps its own outline and is
	// sized to the macOS icon grid.
	ShapeAuto     Shape = "auto"
	ShapeSquircle Shape = "squircle"
	ShapeNone     Shape = "none"
)

// Options configures Generate.
type Options struct {
	// Platforms to generate; empty means all.
	Platforms []Platform
	// Name is the file name used for the Linux, Windows and web icons and the
	// web manifest. Default: "app".
	Name string
	// Background fills transparency where a platform needs an opaque icon
	// (iOS, Android, web touch and maskable icons). nil means white.
	Background *color.NRGBA
	// Padding is the margin on each side as a fraction of the visible icon
	// (0 to 0.4). Negative means automatic: 10% for artwork with
	// transparency, none for opaque artwork.
	Padding float64
	// MacOSShape controls the macOS squircle. Default: ShapeAuto.
	MacOSShape Shape
}

// Report lists what Generate wrote.
type Report struct {
	// Outputs maps each platform to the files or folders it produced,
	// relative to the output directory.
	Outputs  map[Platform][]string
	Files    int
	Warnings []string
}

const (
	master = 1024 // working size of the artwork
	// Android adaptive icons are 108dp layers of which a 72dp viewport is shown.
	androidViewport = 72.0 / 108.0
	// macOS (11+) icon grid: an 824px body centered on a 1024px canvas.
	macBody = 824
)

type generator struct {
	outDir      string
	opts        Options
	art         *image.NRGBA // square, master x master
	transparent bool
	pad         float64 // effective padding for composited icons
	asIsPad     float64 // padding for icons used as they are (only when set explicitly)
	bg          color.NRGBA
	bgSet       bool
	report      *Report
	needsBG     bool
}

// Generate writes the icon files for every requested platform into outDir.
func Generate(src image.Image, outDir string, o Options) (*Report, error) {
	if o.Padding > 0.4 {
		return nil, fmt.Errorf("padding must be at most 40%%")
	}
	if o.MacOSShape == "" {
		o.MacOSShape = ShapeAuto
	}
	switch o.MacOSShape {
	case ShapeAuto, ShapeSquircle, ShapeNone:
	default:
		return nil, fmt.Errorf("unknown macOS shape: %s (expected auto, squircle or none)", o.MacOSShape)
	}
	if len(o.Platforms) == 0 {
		o.Platforms = AllPlatforms
	}
	o.Name = SanitizeName(o.Name)

	g := &generator{outDir: outDir, opts: o, report: &Report{Outputs: map[Platform][]string{}}}
	g.prepare(src)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	for _, p := range o.Platforms {
		var err error
		switch p {
		case IOS:
			err = g.ios()
		case MacOS:
			err = g.macos()
		case IconComposer:
			err = g.iconComposer()
		case Android:
			err = g.android()
		case Windows:
			err = g.windows()
		case Linux:
			err = g.linux()
		case Web:
			err = g.web()
		default:
			err = fmt.Errorf("unknown platform: %s", p)
		}
		if err != nil {
			return nil, fmt.Errorf("%s icons: %w", p, err)
		}
	}
	if g.needsBG && !g.bgSet {
		g.warn("the input has transparency, so the iOS, Android and web icons that must be opaque have a white background; choose one with --bg")
	}
	return g.report, nil
}

var nameRE = regexp.MustCompile(`[^a-z0-9._-]+`)

// SanitizeName turns a name into a safe lowercase file name ("app" if empty).
func SanitizeName(name string) string {
	n := strings.Trim(nameRE.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-"), "-.")
	if n == "" {
		return "app"
	}
	return n
}

func (g *generator) warn(msg string) { g.report.Warnings = append(g.report.Warnings, msg) }

// prepare squares the source, scales it to the working size and resolves
// the background and padding.
func (g *generator) prepare(src image.Image) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	art := imaging.Clone(src)
	if w != h {
		g.warn(fmt.Sprintf("the input is %dx%d, not square; it was centered on a transparent square", w, h))
		side := max(w, h)
		canvas := imaging.New(side, side, color.NRGBA{})
		art = imaging.Overlay(canvas, art, image.Pt((side-w)/2, (side-h)/2), 1.0)
	}
	if max(w, h) < master {
		g.warn(fmt.Sprintf("the input is %dx%d; icons larger than that were scaled up and may look soft (use 1024x1024 or larger)", w, h))
	}
	g.art = scaleTo(art, master)
	g.transparent = !pimage.IsOpaque(g.art)

	g.pad = g.opts.Padding
	if g.pad < 0 {
		g.pad = 0
		if g.transparent {
			g.pad = 0.1
		}
	} else {
		g.asIsPad = g.opts.Padding
	}
	g.bg = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	if c := g.opts.Background; c != nil {
		g.bgSet = true
		// Opaque icons need an opaque color: blend a translucent one over white.
		a := float64(c.A) / 255
		mix := func(v uint8) uint8 { return uint8(math.Round(float64(v)*a + 255*(1-a))) }
		g.bg = color.NRGBA{R: mix(c.R), G: mix(c.G), B: mix(c.B), A: 255}
	}
}

// inner is the artwork scaled to fraction of a size x size transparent canvas.
func (g *generator) inner(size int, fraction float64) *image.NRGBA {
	return place(g.art, size, int(math.Round(float64(size)*fraction)))
}

// opaqueIcon is the artwork inside the padding on the background color.
func (g *generator) opaqueIcon(size int) *image.NRGBA {
	if g.transparent {
		g.needsBG = true
	}
	return onColor(g.inner(size, 1-2*g.pad), g.bg)
}

// asIs is the artwork with only explicitly requested padding.
func (g *generator) asIs() *image.NRGBA { return g.inner(master, 1-2*g.asIsPad) }

func (g *generator) path(rel ...string) string {
	return filepath.Join(append([]string{g.outDir}, rel...)...)
}

func (g *generator) write(data []byte, rel ...string) error {
	p := g.path(rel...)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := pimage.WriteFileAtomic(p, data); err != nil {
		return err
	}
	g.report.Files++
	return nil
}

func (g *generator) writePNG(img image.Image, rel ...string) error {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return err
	}
	return g.write(buf.Bytes(), rel...)
}

func (g *generator) writeJSON(v any, rel ...string) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return g.write(append(data, '\n'), rel...)
}

func (g *generator) output(p Platform, rel string) {
	g.report.Outputs[p] = append(g.report.Outputs[p], filepath.ToSlash(rel))
}

// ---- Apple ----

type catalogImage struct {
	Filename string `json:"filename"`
	Idiom    string `json:"idiom"`
	Platform string `json:"platform,omitempty"`
	Scale    string `json:"scale,omitempty"`
	Size     string `json:"size"`
}

type catalog struct {
	Images []catalogImage `json:"images"`
	Info   struct {
		Author  string `json:"author"`
		Version int    `json:"version"`
	} `json:"info"`
}

func newCatalog(images []catalogImage) catalog {
	c := catalog{Images: images}
	c.Info.Author = "xcode"
	c.Info.Version = 1
	return c
}

// ios writes a single-size (Xcode 14+) iOS app icon set. iOS rounds the
// corners itself and rejects transparency, so the icon is a full opaque square.
func (g *generator) ios() error {
	dir := filepath.Join("ios", "AppIcon.appiconset")
	if err := g.writePNG(g.opaqueIcon(master), dir, "AppIcon-1024.png"); err != nil {
		return err
	}
	c := newCatalog([]catalogImage{{Filename: "AppIcon-1024.png", Idiom: "universal", Platform: "ios", Size: "1024x1024"}})
	if err := g.writeJSON(c, dir, "Contents.json"); err != nil {
		return err
	}
	g.output(IOS, dir)
	return nil
}

// macIcon is the 1024px macOS icon: on the macOS grid with a squircle and a
// shadow, or the artwork as it is.
func (g *generator) macIcon() *image.NRGBA {
	shape := g.opts.MacOSShape
	if shape == ShapeAuto && g.transparent && !g.bgSet {
		// Shaped artwork: keep its own outline, sized to the macOS grid.
		pad := g.pad
		if g.opts.Padding < 0 {
			pad = 0
		}
		return place(g.art, master, int(math.Round(macBody*(1-2*pad))))
	}
	if shape == ShapeNone {
		return g.asIs()
	}
	body := onColor(place(g.art, macBody, int(math.Round(macBody*(1-2*g.pad)))), g.bg)
	body = applyMask(body, coverageMask(macBody, squircle(0, 0, macBody)))
	off := (master - macBody) / 2
	canvas := imaging.Overlay(imaging.New(master, master, color.NRGBA{}), body, image.Pt(off, off), 1.0)
	return dropShadow(canvas, 10, 10, 0.3)
}

func (g *generator) macos() error {
	icon := g.macIcon()
	var buf bytes.Buffer
	if err := icns.NewEncoder(&buf).WithAlgorithm(icns.Lanczos3).Encode(icon); err != nil {
		return err
	}
	if err := g.write(buf.Bytes(), "macos", "AppIcon.icns"); err != nil {
		return err
	}
	g.output(MacOS, "macos/AppIcon.icns")

	dir := filepath.Join("macos", "AppIcon.appiconset")
	var images []catalogImage
	for _, pt := range []int{16, 32, 128, 256, 512} {
		for _, scale := range []int{1, 2} {
			name := fmt.Sprintf("icon_%dx%d.png", pt, pt)
			if scale == 2 {
				name = fmt.Sprintf("icon_%dx%d@2x.png", pt, pt)
			}
			if err := g.writePNG(scaleTo(icon, pt*scale), dir, name); err != nil {
				return err
			}
			images = append(images, catalogImage{
				Filename: name, Idiom: "mac", Scale: fmt.Sprintf("%dx", scale), Size: fmt.Sprintf("%dx%d", pt, pt),
			})
		}
	}
	if err := g.writeJSON(newCatalog(images), dir, "Contents.json"); err != nil {
		return err
	}
	g.output(MacOS, dir)
	return nil
}

// Icon Composer (.icon) document, as written by Xcode 26's Icon Composer.
type icDocument struct {
	Fill               any         `json:"fill"`
	Groups             []icGroup   `json:"groups"`
	SupportedPlatforms icPlatforms `json:"supported-platforms"`
}

type icGroup struct {
	Layers       []icLayer `json:"layers"`
	Shadow       icShadow  `json:"shadow"`
	Translucency icTransl  `json:"translucency"`
}

type icLayer struct {
	Glass     bool   `json:"glass"`
	ImageName string `json:"image-name"`
	Name      string `json:"name"`
}

type icShadow struct {
	Kind    string  `json:"kind"`
	Opacity float64 `json:"opacity"`
}

type icTransl struct {
	Enabled bool    `json:"enabled"`
	Value   float64 `json:"value"`
}

type icPlatforms struct {
	Circles []string `json:"circles"`
	Squares string   `json:"squares"`
}

// iconComposer writes an Icon Composer document (Xcode 26+) for iOS, iPadOS,
// macOS and watchOS. Artwork with transparency becomes a Liquid Glass layer
// over a fill; opaque artwork is a single flat layer.
func (g *generator) iconComposer() error {
	dir := filepath.Join("icon-composer", "AppIcon.icon")
	var fill any = "automatic"
	layer := icLayer{ImageName: "AppIcon.png", Name: "AppIcon"}
	var img *image.NRGBA
	if g.transparent {
		img = g.inner(master, 1-2*g.pad)
		layer.Glass = true
		if g.bgSet {
			fill = map[string]string{"solid": iconColor(g.bg)}
		}
	} else {
		img = g.asIs()
	}
	if err := g.writePNG(img, dir, "Assets", "AppIcon.png"); err != nil {
		return err
	}
	doc := icDocument{
		Fill: fill,
		Groups: []icGroup{{
			Layers:       []icLayer{layer},
			Shadow:       icShadow{Kind: "neutral", Opacity: 0.5},
			Translucency: icTransl{Enabled: true, Value: 0.5},
		}},
		SupportedPlatforms: icPlatforms{Circles: []string{"watchOS"}, Squares: "shared"},
	}
	if err := g.writeJSON(doc, dir, "icon.json"); err != nil {
		return err
	}
	g.output(IconComposer, dir)
	return nil
}

func iconColor(c color.NRGBA) string {
	f := func(v uint8) float64 { return float64(v) / 255 }
	return fmt.Sprintf("srgb:%.5f,%.5f,%.5f,%.5f", f(c.R), f(c.G), f(c.B), f(c.A))
}

// ---- Android ----

var androidDensities = []struct {
	name  string
	scale float64
}{{"mdpi", 1}, {"hdpi", 1.5}, {"xhdpi", 2}, {"xxhdpi", 3}, {"xxxhdpi", 4}}

const adaptiveXML = `<?xml version="1.0" encoding="utf-8"?>
<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">
    <background android:drawable="%s" />
    <foreground android:drawable="@mipmap/ic_launcher_foreground" />%s
</adaptive-icon>
`

// android writes adaptive icon layers (API 26+), a monochrome layer for
// themed icons (API 33+) when the artwork has transparency, legacy square
// and round launcher icons, and the 512px Play Store icon.
func (g *generator) android() error {
	viewport := int(math.Round(master * androidViewport * (1 - 2*g.pad)))
	var fg, bgLayer *image.NRGBA
	bgRef := "@color/ic_launcher_background"
	mono := false
	if !g.transparent && g.pad == 0 {
		// Opaque full-bleed artwork is the background layer; its edges are
		// extended into the area outside the viewport that parallax reveals.
		bgLayer = extendEdges(scaleTo(g.art, viewport), master)
		fg = imaging.New(master, master, color.NRGBA{})
		bgRef = "@mipmap/ic_launcher_background"
	} else {
		fg = place(g.art, master, viewport)
		mono = g.transparent
		g.needsBG = g.needsBG || g.transparent
	}

	full := bgLayer
	if full == nil {
		full = imaging.New(master, master, g.bg)
	}
	full = imaging.Overlay(full, fg, image.Point{}, 1.0)
	vp := int(math.Round(master * androidViewport))
	visible := imaging.CropCenter(full, vp, vp)

	square := g.legacy(visible, false)
	round := g.legacy(visible, true)
	for _, d := range androidDensities {
		dir := filepath.Join("android", "res", "mipmap-"+d.name)
		layer := int(math.Round(108 * d.scale))
		legacy := int(math.Round(48 * d.scale))
		if err := g.writePNG(scaleTo(fg, layer), dir, "ic_launcher_foreground.png"); err != nil {
			return err
		}
		if bgLayer != nil {
			if err := g.writePNG(scaleTo(bgLayer, layer), dir, "ic_launcher_background.png"); err != nil {
				return err
			}
		}
		if mono {
			if err := g.writePNG(scaleTo(silhouette(fg), layer), dir, "ic_launcher_monochrome.png"); err != nil {
				return err
			}
		}
		if err := g.writePNG(scaleTo(square, legacy), dir, "ic_launcher.png"); err != nil {
			return err
		}
		if err := g.writePNG(scaleTo(round, legacy), dir, "ic_launcher_round.png"); err != nil {
			return err
		}
	}

	monoXML := ""
	if mono {
		monoXML = "\n    <monochrome android:drawable=\"@mipmap/ic_launcher_monochrome\" />"
	}
	xml := []byte(fmt.Sprintf(adaptiveXML, bgRef, monoXML))
	for _, name := range []string{"ic_launcher.xml", "ic_launcher_round.xml"} {
		if err := g.write(xml, "android", "res", "mipmap-anydpi-v26", name); err != nil {
			return err
		}
	}
	if bgLayer == nil {
		colors := fmt.Sprintf("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<resources>\n    <color name=\"ic_launcher_background\">#%02X%02X%02X</color>\n</resources>\n",
			g.bg.R, g.bg.G, g.bg.B)
		if err := g.write([]byte(colors), "android", "res", "values", "ic_launcher_background.xml"); err != nil {
			return err
		}
	}
	if err := g.writePNG(scaleTo(visible, 512), "android", "play-store-512.png"); err != nil {
		return err
	}
	g.output(Android, "android/res")
	g.output(Android, "android/play-store-512.png")
	return nil
}

// legacy shapes the visible icon for launchers older than Android 8: a
// rounded square or a circle with a small margin, as Android Studio makes them.
func (g *generator) legacy(visible *image.NRGBA, round bool) *image.NRGBA {
	body := int(math.Round(master * 44.0 / 48.0))
	off := float64(master-body) / 2
	var inside insideFunc
	if round {
		inside = circle(off, off, float64(body))
	} else {
		inside = roundedSquare(off, off, float64(body), float64(body)*0.1)
	}
	canvas := imaging.Overlay(imaging.New(master, master, color.NRGBA{}), scaleTo(visible, body), image.Pt(int(off), int(off)), 1.0)
	return applyMask(canvas, coverageMask(master, inside))
}

// ---- Windows, Linux, web ----

func (g *generator) ico(sizes []int, rel ...string) error {
	src := g.asIs()
	imgs := make([]image.Image, len(sizes))
	for i, s := range sizes {
		imgs[i] = scaleTo(src, s)
	}
	var buf bytes.Buffer
	if err := ico.EncodeAll(&buf, imgs); err != nil {
		return err
	}
	return g.write(buf.Bytes(), rel...)
}

func (g *generator) windows() error {
	name := g.opts.Name + ".ico"
	if err := g.ico([]int{16, 20, 24, 32, 40, 48, 64, 256}, "windows", name); err != nil {
		return err
	}
	g.output(Windows, "windows/"+name)
	return nil
}

func (g *generator) linux() error {
	src := g.asIs()
	for _, s := range []int{16, 22, 24, 32, 48, 64, 128, 256, 512} {
		dir := fmt.Sprintf("%dx%d", s, s)
		if err := g.writePNG(scaleTo(src, s), "linux", "hicolor", dir, "apps", g.opts.Name+".png"); err != nil {
			return err
		}
	}
	g.output(Linux, "linux/hicolor")
	return nil
}

type manifestIcon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose,omitempty"`
}

const webHead = `<link rel="icon" href="/favicon.ico" sizes="any">
<link rel="apple-touch-icon" href="/apple-touch-icon.png">
<link rel="manifest" href="/site.webmanifest">
`

func (g *generator) web() error {
	if err := g.ico([]int{16, 32, 48}, "web", "favicon.ico"); err != nil {
		return err
	}
	src := g.asIs()
	for _, s := range []int{192, 512} {
		if err := g.writePNG(scaleTo(src, s), "web", fmt.Sprintf("icon-%d.png", s)); err != nil {
			return err
		}
	}
	opaque := g.opaqueIcon(master)
	if err := g.writePNG(scaleTo(opaque, 512), "web", "icon-maskable-512.png"); err != nil {
		return err
	}
	if err := g.writePNG(scaleTo(opaque, 180), "web", "apple-touch-icon.png"); err != nil {
		return err
	}
	manifest := map[string]any{
		"name": g.opts.Name,
		"icons": []manifestIcon{
			{Src: "/icon-192.png", Sizes: "192x192", Type: "image/png"},
			{Src: "/icon-512.png", Sizes: "512x512", Type: "image/png"},
			{Src: "/icon-maskable-512.png", Sizes: "512x512", Type: "image/png", Purpose: "maskable"},
		},
	}
	if err := g.writeJSON(manifest, "web", "site.webmanifest"); err != nil {
		return err
	}
	if err := g.write([]byte(webHead), "web", "head.html"); err != nil {
		return err
	}
	g.output(Web, "web")
	return nil
}

// Sorted returns the report's platforms in output order.
func (r *Report) Sorted() []Platform {
	var ps []Platform
	for p := range r.Outputs {
		ps = append(ps, p)
	}
	order := map[Platform]int{}
	for i, p := range AllPlatforms {
		order[p] = i
	}
	sort.Slice(ps, func(i, j int) bool { return order[ps[i]] < order[ps[j]] })
	return ps
}
