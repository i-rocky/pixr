package image

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"

	"github.com/disintegration/imaging"
)

// ResizeMode defines how the image should be resized
type ResizeMode string

const (
	// ResizeModeFit scales the image to fit within the target box, keeping its
	// aspect ratio, and pads the rest of the box with PadColor.
	ResizeModeFit ResizeMode = "fit"
	// ResizeModeFill scales the image to cover the target box, keeping its
	// aspect ratio, and crops the excess around the center.
	ResizeModeFill ResizeMode = "fill"
	// ResizeModeStretch scales the image to exactly the target size, ignoring its aspect ratio.
	ResizeModeStretch ResizeMode = "stretch"
)

// ProcessOptions contains all options for image processing.
type ProcessOptions struct {
	// Width and Height are the target size. 0 means "derive from the source":
	// both 0 keeps the original size; one 0 scales it to keep the aspect ratio.
	Width  int
	Height int
	// ResizeMode applies when both Width and Height are set.
	ResizeMode ResizeMode
	// Quality (1-100) applies to the lossy encoders: JPEG, WebP, AVIF and JPEG XL.
	Quality int
	// Lossless selects lossless encoding for WebP, AVIF and JPEG XL.
	Lossless bool
	// OutputFormat overrides the format implied by the output file's extension.
	OutputFormat string
	// PadColor fills the padding added by fit mode, and replaces transparency
	// when the output format has no alpha channel (JPEG, BMP).
	PadColor color.NRGBA
}

// Result describes a successfully written image.
type Result struct {
	Format   Format
	Width    int
	Height   int
	Frames   int
	Warnings []string
}

// DefaultOptions returns the default processing options: keep the original
// size, fit mode, quality 85, white padding.
func DefaultOptions() ProcessOptions {
	return ProcessOptions{
		ResizeMode: ResizeModeFit,
		Quality:    85,
		PadColor:   color.NRGBA{R: 255, G: 255, B: 255, A: 255},
	}
}

// ProcessImage processes an image according to the provided options.
func ProcessImage(inputPath, outputPath string, options ProcessOptions) error {
	_, err := Process(inputPath, outputPath, options)
	return err
}

// Process reads inputPath, transforms it according to options and writes
// outputPath. The output file is replaced atomically: on any error, an
// existing file at outputPath is left untouched and no partial file remains.
func Process(inputPath, outputPath string, options ProcessOptions) (*Result, error) {
	if options.Width < 0 || options.Height < 0 {
		return nil, fmt.Errorf("width and height must not be negative")
	}
	if options.Quality < 1 || options.Quality > 100 {
		return nil, fmt.Errorf("quality must be between 1 and 100")
	}
	if options.ResizeMode == "" {
		options.ResizeMode = ResizeModeFit
	}
	switch options.ResizeMode {
	case ResizeModeFit, ResizeModeFill, ResizeModeStretch:
	default:
		return nil, fmt.Errorf("unknown resize mode: %s", options.ResizeMode)
	}

	// Validate the output format before doing any work.
	var outFormat Format
	var err error
	if options.OutputFormat != "" {
		outFormat, err = ParseFormat(options.OutputFormat)
	} else {
		outFormat, err = FormatFromPath(outputPath)
	}
	if err != nil {
		return nil, err
	}
	info := formats[outFormat]
	if !info.canEncode {
		return nil, fmt.Errorf("writing %s images is not supported (pixr can only read them)", formatName(outFormat))
	}
	if options.Width > 0 && options.Height > 0 {
		if err := checkOutputDims(outFormat, options.Width, options.Height); err != nil {
			return nil, err
		}
	}

	pic, err := Open(inputPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open image: %w", err)
	}

	src := pic.Bounds()
	w, h := TargetSize(src.Dx(), src.Dy(), options.Width, options.Height)
	if err := checkOutputDims(outFormat, w, h); err != nil {
		return nil, err
	}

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
		out := Resize(frame, w, h, options.ResizeMode, options.PadColor)
		if !info.alpha && !opaque(out) {
			out = flatten(out, bg)
		}
		pic.Frames[i] = out
	}
	res.Frames = len(pic.Frames)

	if err := writeAtomic(outputPath, func(buf *bytes.Buffer) error {
		return encode(buf, pic, outFormat, options)
	}); err != nil {
		return nil, fmt.Errorf("failed to write %s: %w", outputPath, err)
	}
	return res, nil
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

// Resize scales img to exactly width x height using mode. In fit mode, when
// the scaled image does not fill the box, it is centered on a canvas of
// padColor (transparent areas of the image then show padColor too).
func Resize(img image.Image, width, height int, mode ResizeMode, padColor color.NRGBA) *image.NRGBA {
	b := img.Bounds()
	if b.Dx() == width && b.Dy() == height {
		return imaging.Clone(img)
	}
	switch mode {
	case ResizeModeFill:
		return imaging.Fill(img, width, height, imaging.Center, imaging.Lanczos)
	case ResizeModeStretch:
		return imaging.Resize(img, width, height, imaging.Lanczos)
	default:
		scaled := fitWithin(img, width, height)
		if scaled.Bounds().Dx() == width && scaled.Bounds().Dy() == height {
			return scaled
		}
		canvas := imaging.New(width, height, padColor)
		return imaging.OverlayCenter(canvas, scaled, 1.0)
	}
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

// writeAtomic encodes into memory, writes a temporary file next to path and
// renames it into place, so failures never leave a partial or empty output.
func writeAtomic(path string, encodeFn func(*bytes.Buffer) error) error {
	var buf bytes.Buffer
	if err := encodeFn(&buf); err != nil {
		return err
	}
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
	if _, err := tmp.Write(buf.Bytes()); err != nil {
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
