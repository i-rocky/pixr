package image

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/disintegration/imaging"
)

// ResizeMode defines how the image should be resized
type ResizeMode string

const (
	// ResizeModeFit scales the image to fit within the target box, keeping its
	// aspect ratio, and pads the rest of the box with PadColor.
	ResizeModeFit ResizeMode = "fit"
	// ResizeModeFill scales the image to cover the target box, keeping its
	// aspect ratio, and crops the excess (around the Anchor).
	ResizeModeFill ResizeMode = "fill"
	// ResizeModeStretch scales the image to exactly the target size, ignoring its aspect ratio.
	ResizeModeStretch ResizeMode = "stretch"
)

// Anchor is the part of the image kept when fill mode crops, and where fit
// mode places the image when it pads.
type Anchor string

const (
	AnchorCenter      Anchor = "center"
	AnchorTop         Anchor = "top"
	AnchorBottom      Anchor = "bottom"
	AnchorLeft        Anchor = "left"
	AnchorRight       Anchor = "right"
	AnchorTopLeft     Anchor = "top-left"
	AnchorTopRight    Anchor = "top-right"
	AnchorBottomLeft  Anchor = "bottom-left"
	AnchorBottomRight Anchor = "bottom-right"
)

// anchorPos maps an anchor to horizontal and vertical positions: 0 = start,
// 1 = middle, 2 = end.
var anchorPos = map[Anchor][2]int{
	AnchorCenter: {1, 1}, AnchorTop: {1, 0}, AnchorBottom: {1, 2},
	AnchorLeft: {0, 1}, AnchorRight: {2, 1},
	AnchorTopLeft: {0, 0}, AnchorTopRight: {2, 0},
	AnchorBottomLeft: {0, 2}, AnchorBottomRight: {2, 2},
}

// ParseAnchor parses an anchor name such as "top" or "bottom-right".
func ParseAnchor(s string) (Anchor, error) {
	a := Anchor(strings.ToLower(strings.TrimSpace(s)))
	switch a {
	case "":
		return AnchorCenter, nil
	case "north":
		return AnchorTop, nil
	case "south":
		return AnchorBottom, nil
	case "west":
		return AnchorLeft, nil
	case "east":
		return AnchorRight, nil
	}
	if _, ok := anchorPos[a]; !ok {
		return "", fmt.Errorf("invalid anchor: %s (expected center, top, bottom, left, right, top-left, top-right, bottom-left or bottom-right)", s)
	}
	return a, nil
}

// ProcessOptions contains all options for image processing.
type ProcessOptions struct {
	// Width and Height are the target size. 0 means "derive from the source":
	// both 0 keeps the original size; one 0 scales it to keep the aspect ratio.
	Width  int
	Height int
	// Scale resizes both sides by a factor (0.5 = 50%). It cannot be combined
	// with Width, Height or MaxSide.
	Scale float64
	// MaxSide sets the longer side, keeping the aspect ratio. It cannot be
	// combined with Width, Height or Scale.
	MaxSide int
	// NoUpscale never enlarges the image: images that already fit within the
	// requested size keep their original size, and fill and stretch only shrink.
	NoUpscale bool
	// ResizeMode applies when both Width and Height are set.
	ResizeMode ResizeMode
	// Anchor is the part of the image fill mode keeps, and where fit mode
	// places the image within the padding. Default: center.
	Anchor Anchor
	// Quality (1-100) applies to the lossy encoders: JPEG, WebP, AVIF and JPEG XL.
	Quality int
	// TargetBytes, when > 0, picks the highest quality whose output is at most
	// this many bytes (lossy formats only). Quality is then ignored.
	TargetBytes int64
	// Lossless selects lossless encoding for WebP, AVIF and JPEG XL.
	Lossless bool
	// OutputFormat overrides the format implied by the output file's extension.
	OutputFormat string
	// PadColor fills the padding added by fit mode, and replaces transparency
	// when the output format has no alpha channel (JPEG, BMP).
	PadColor color.NRGBA
	// Stdin and Stdout are used for the input and output name "-"
	// (default: os.Stdin and os.Stdout).
	Stdin  io.Reader
	Stdout io.Writer
}

// Result describes a successfully written image.
type Result struct {
	Format   Format
	Width    int
	Height   int
	Frames   int
	Bytes    int
	Quality  int // the quality used, when TargetBytes picked it
	Warnings []string
}

// DefaultOptions returns the default processing options: keep the original
// size, fit mode, quality 85, white padding.
func DefaultOptions() ProcessOptions {
	return ProcessOptions{
		ResizeMode: ResizeModeFit,
		Anchor:     AnchorCenter,
		Quality:    85,
		PadColor:   color.NRGBA{R: 255, G: 255, B: 255, A: 255},
	}
}

// ProcessImage processes an image according to the provided options.
func ProcessImage(inputPath, outputPath string, options ProcessOptions) error {
	_, err := Process(inputPath, outputPath, options)
	return err
}

func (o *ProcessOptions) validate() error {
	if o.Width < 0 || o.Height < 0 {
		return fmt.Errorf("width and height must not be negative")
	}
	if o.MaxSide < 0 {
		return fmt.Errorf("the maximum side must not be negative")
	}
	if o.Scale < 0 || math.IsNaN(o.Scale) || math.IsInf(o.Scale, 0) {
		return fmt.Errorf("the scale must be a positive number")
	}
	sizing := 0
	if o.Width > 0 || o.Height > 0 {
		sizing++
	}
	if o.Scale > 0 {
		sizing++
	}
	if o.MaxSide > 0 {
		sizing++
	}
	if sizing > 1 {
		return fmt.Errorf("use only one of: a width/height, a percentage or a maximum side")
	}
	if o.Quality < 1 || o.Quality > 100 {
		return fmt.Errorf("quality must be between 1 and 100")
	}
	if o.TargetBytes < 0 {
		return fmt.Errorf("the target file size must not be negative")
	}
	if o.TargetBytes > 0 && o.Lossless {
		return fmt.Errorf("a target file size cannot be combined with lossless encoding")
	}
	if o.ResizeMode == "" {
		o.ResizeMode = ResizeModeFit
	}
	switch o.ResizeMode {
	case ResizeModeFit, ResizeModeFill, ResizeModeStretch:
	default:
		return fmt.Errorf("unknown resize mode: %s", o.ResizeMode)
	}
	if o.Anchor == "" {
		o.Anchor = AnchorCenter
	}
	if _, ok := anchorPos[o.Anchor]; !ok {
		return fmt.Errorf("unknown anchor: %s", o.Anchor)
	}
	return nil
}

// outputFormat resolves the output format from the options and the output
// name. For standard output without --format it returns "", false: the
// input's format is used once it is known.
func outputFormat(outputPath string, o ProcessOptions) (Format, bool, error) {
	if o.OutputFormat != "" {
		f, err := ParseFormat(o.OutputFormat)
		return f, true, err
	}
	if outputPath == Stdio {
		return "", false, nil
	}
	f, err := FormatFromPath(outputPath)
	return f, true, err
}

func checkEncodable(f Format, o ProcessOptions) error {
	info := formats[f]
	if !info.canEncode {
		return fmt.Errorf("writing %s images is not supported (pixr can only read them)", formatName(f))
	}
	if o.TargetBytes > 0 && !info.lossy {
		return fmt.Errorf("a target file size needs a lossy output format (JPEG, WebP, AVIF or JPEG XL), not %s", formatName(f))
	}
	return nil
}

// Process reads inputPath (a file, "-" for standard input, or an http(s)
// URL), transforms it according to options and writes outputPath ("-" for
// standard output). The output file is replaced atomically: on any error, an
// existing file at outputPath is left untouched and no partial file remains.
func Process(inputPath, outputPath string, options ProcessOptions) (*Result, error) {
	if err := options.validate(); err != nil {
		return nil, err
	}

	// Validate the output format before doing any work.
	outFormat, known, err := outputFormat(outputPath, options)
	if err != nil {
		return nil, err
	}
	if known {
		if err := checkEncodable(outFormat, options); err != nil {
			return nil, err
		}
		if options.Width > 0 && options.Height > 0 && !options.NoUpscale {
			if err := checkOutputDims(outFormat, options.Width, options.Height); err != nil {
				return nil, err
			}
		}
	}

	pic, err := Load(inputPath, options.Stdin)
	if err != nil {
		return nil, fmt.Errorf("failed to open image: %w", err)
	}
	if !known {
		outFormat = pic.Format
		if err := checkEncodable(outFormat, options); err != nil {
			return nil, fmt.Errorf("%w; choose an output format with --format", err)
		}
	}

	src := pic.Bounds()
	w, h, mode := OutputSize(src.Dx(), src.Dy(), options)
	if err := checkOutputDims(outFormat, w, h); err != nil {
		return nil, err
	}

	info := formats[outFormat]
	res := &Result{Format: outFormat, Width: w, Height: h}
	if pic.Animated() && !info.animated {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"input is animated (%d frames) but %s output holds one image; only the first frame was written",
			len(pic.Frames), formatName(outFormat)))
		pic.Frames, pic.Delays = pic.Frames[:1], nil
	}
	if len(pic.ICC) > 0 && outFormat != FormatJPEG && outFormat != FormatPNG {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"the input's embedded color profile is not carried into %s output; colors may shift", formatName(outFormat)))
	}

	bg := flattenColor(options.PadColor)
	for i, frame := range pic.Frames {
		out := ResizeAnchored(frame, w, h, mode, options.PadColor, options.Anchor)
		if !info.alpha && !opaque(out) {
			out = flatten(out, bg)
		}
		pic.Frames[i] = out
	}
	res.Frames = len(pic.Frames)

	var data []byte
	if options.TargetBytes > 0 {
		if data, res.Quality, err = encodeToSize(pic, outFormat, options); err != nil {
			return nil, err
		}
	} else {
		var buf bytes.Buffer
		if err := encode(&buf, pic, outFormat, options); err != nil {
			return nil, fmt.Errorf("failed to write %s: %w", outputPath, err)
		}
		data = buf.Bytes()
	}
	res.Bytes = len(data)

	if outputPath == Stdio {
		stdout := options.Stdout
		if stdout == nil {
			stdout = os.Stdout
		}
		if _, err := stdout.Write(data); err != nil {
			return nil, fmt.Errorf("failed to write to standard output: %w", err)
		}
		return res, nil
	}
	if err := WriteFileAtomic(outputPath, data); err != nil {
		return nil, fmt.Errorf("failed to write %s: %w", outputPath, err)
	}
	return res, nil
}

// encodeToSize finds the highest quality whose encoding fits in
// opts.TargetBytes, by binary search over 1..100.
func encodeToSize(pic *Picture, f Format, opts ProcessOptions) ([]byte, int, error) {
	try := func(q int) ([]byte, error) {
		o := opts
		o.Quality = q
		var buf bytes.Buffer
		err := encode(&buf, pic, f, o)
		return buf.Bytes(), err
	}
	best, err := try(1)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to encode %s: %w", formatName(f), err)
	}
	if int64(len(best)) > opts.TargetBytes {
		return nil, 0, fmt.Errorf("even at quality 1 the %s output is %s, above the %s target; try a smaller size",
			formatName(f), FormatBytes(int64(len(best))), FormatBytes(opts.TargetBytes))
	}
	bestQ := 1
	lo, hi := 2, 100
	for lo <= hi {
		mid := (lo + hi) / 2
		data, err := try(mid)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to encode %s: %w", formatName(f), err)
		}
		if int64(len(data)) <= opts.TargetBytes {
			best, bestQ = data, mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return best, bestQ, nil
}

// FormatBytes renders a byte count with a decimal unit (1 KB = 1000 bytes).
func FormatBytes(n int64) string {
	switch {
	case n >= 1e9:
		return trimFloat(float64(n)/1e9) + " GB"
	case n >= 1e6:
		return trimFloat(float64(n)/1e6) + " MB"
	case n >= 1e3:
		return trimFloat(float64(n)/1e3) + " KB"
	}
	return fmt.Sprintf("%d B", n)
}

func trimFloat(v float64) string {
	s := fmt.Sprintf("%.1f", v)
	return strings.TrimSuffix(s, ".0")
}

// OutputSize resolves the output size and the effective resize mode from the
// source size and the sizing options.
func OutputSize(srcW, srcH int, o ProcessOptions) (int, int, ResizeMode) {
	mode := o.ResizeMode
	if mode == "" {
		mode = ResizeModeFit
	}
	var w, h int
	switch {
	case o.Scale > 0:
		w = max(1, int(math.Round(float64(srcW)*o.Scale)))
		h = max(1, int(math.Round(float64(srcH)*o.Scale)))
	case o.MaxSide > 0 && srcW >= srcH:
		w, h = TargetSize(srcW, srcH, o.MaxSide, 0)
	case o.MaxSide > 0:
		w, h = TargetSize(srcW, srcH, 0, o.MaxSide)
	default:
		w, h = TargetSize(srcW, srcH, o.Width, o.Height)
	}
	if !o.NoUpscale || (w <= srcW && h <= srcH) {
		return w, h, mode
	}
	// The request would enlarge the image somewhere.
	if o.Width > 0 && o.Height > 0 {
		switch mode {
		case ResizeModeFill, ResizeModeStretch:
			// Shrink the box to the source; fill then only crops or shrinks.
			return min(w, srcW), min(h, srcH), mode
		}
		if srcW <= w && srcH <= h {
			return srcW, srcH, mode // already fits: keep it as is
		}
		return w, h, mode // larger on one side: fit shrinks it
	}
	return srcW, srcH, mode
}

// TargetSize resolves the output size from the source size and the requested
// width and height, where 0 means "derive it from the source".
func TargetSize(srcW, srcH, width, height int) (int, int) {
	switch {
	case width > 0 && height > 0:
		return width, height
	case width > 0:
		return width, max(1, int(math.Round(float64(srcH)*float64(width)/float64(srcW))))
	case height > 0:
		return max(1, int(math.Round(float64(srcW)*float64(height)/float64(srcH)))), height
	default:
		return srcW, srcH
	}
}

// Resize scales img to exactly width x height using mode, centered. See
// ResizeAnchored.
func Resize(img image.Image, width, height int, mode ResizeMode, padColor color.NRGBA) *image.NRGBA {
	return ResizeAnchored(img, width, height, mode, padColor, AnchorCenter)
}

// ResizeAnchored scales img to exactly width x height using mode. In fit
// mode, when the scaled image does not fill the box, it is placed at anchor
// on a canvas of padColor (transparent areas of the image then show padColor
// too). In fill mode, anchor is the part of the image that is kept.
func ResizeAnchored(img image.Image, width, height int, mode ResizeMode, padColor color.NRGBA, anchor Anchor) *image.NRGBA {
	b := img.Bounds()
	if b.Dx() == width && b.Dy() == height {
		return imaging.Clone(img)
	}
	switch mode {
	case ResizeModeFill:
		return imaging.Fill(img, width, height, imagingAnchor(anchor), imaging.Lanczos)
	case ResizeModeStretch:
		return imaging.Resize(img, width, height, imaging.Lanczos)
	default:
		scaled := fitWithin(img, width, height)
		sw, sh := scaled.Bounds().Dx(), scaled.Bounds().Dy()
		if sw == width && sh == height {
			return scaled
		}
		canvas := imaging.New(width, height, padColor)
		pos := anchorPos[anchor]
		if anchor == "" {
			pos = anchorPos[AnchorCenter]
		}
		at := func(p, free int) int { return p * free / 2 }
		return imaging.Overlay(canvas, scaled, image.Pt(at(pos[0], width-sw), at(pos[1], height-sh)), 1.0)
	}
}

func imagingAnchor(a Anchor) imaging.Anchor {
	switch a {
	case AnchorTop:
		return imaging.Top
	case AnchorBottom:
		return imaging.Bottom
	case AnchorLeft:
		return imaging.Left
	case AnchorRight:
		return imaging.Right
	case AnchorTopLeft:
		return imaging.TopLeft
	case AnchorTopRight:
		return imaging.TopRight
	case AnchorBottomLeft:
		return imaging.BottomLeft
	case AnchorBottomRight:
		return imaging.BottomRight
	}
	return imaging.Center
}

// fitWithin scales img up or down to the largest size that fits within
// width x height while preserving its aspect ratio.
func fitWithin(img image.Image, width, height int) *image.NRGBA {
	srcW, srcH := img.Bounds().Dx(), img.Bounds().Dy()
	if srcW <= 0 || srcH <= 0 {
		return &image.NRGBA{}
	}
	scale := math.Min(float64(width)/float64(srcW), float64(height)/float64(srcH))
	newW := max(1, min(width, int(math.Round(float64(srcW)*scale))))
	newH := max(1, min(height, int(math.Round(float64(srcH)*scale))))
	if newW == srcW && newH == srcH {
		return imaging.Clone(img)
	}
	return imaging.Resize(img, newW, newH, imaging.Lanczos)
}

// flattenColor is the opaque color used to replace transparency: the pad
// color composited over white.
func flattenColor(c color.NRGBA) color.NRGBA {
	a := float64(c.A) / 255
	mix := func(v uint8) uint8 { return uint8(math.Round(float64(v)*a + 255*(1-a))) }
	return color.NRGBA{R: mix(c.R), G: mix(c.G), B: mix(c.B), A: 255}
}

// flatten composites img over an opaque background.
func flatten(img *image.NRGBA, bg color.NRGBA) *image.NRGBA {
	b := img.Bounds()
	return imaging.Overlay(imaging.New(b.Dx(), b.Dy(), bg), img, image.Point{}, 1.0)
}

func checkOutputDims(f Format, w, h int) error {
	if err := checkDims("output size", w, h); err != nil {
		return err
	}
	info := formats[f]
	if info.maxDim > 0 && (w > info.maxDim || h > info.maxDim) {
		return fmt.Errorf("%s images can be at most %dx%d (requested %dx%d)", formatName(f), info.maxDim, info.maxDim, w, h)
	}
	if f == FormatICNS {
		if w != h {
			return fmt.Errorf("ICNS icons must be square (requested %dx%d); use a square size such as -s 512x512", w, h)
		}
		if w < 32 {
			return fmt.Errorf("ICNS icons must be at least 32x32 (requested %dx%d)", w, h)
		}
	}
	return nil
}

// WriteFileAtomic writes data to a temporary file next to path and renames it
// into place, so failures never leave a partial or empty file. An existing
// file keeps its permissions.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".pixr-*"+filepath.Ext(path))
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	ok = true
	return nil
}
