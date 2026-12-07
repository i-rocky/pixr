package image

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"io"
	"math"
	"os"

	"github.com/disintegration/imaging"
	"github.com/gen2brain/avif"
	"github.com/gen2brain/jpegxl"
	"github.com/gen2brain/webp"
	"github.com/jackmordaunt/icns"
	ico "github.com/sergeymakinen/go-ico"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

const (
	// MaxDimension is the largest width or height pixr reads or writes.
	MaxDimension = 65535
	// MaxPixels bounds width*height of a decoded or output frame (16384²), so a
	// typo such as -s 100000x100000 fails fast instead of exhausting memory.
	MaxPixels = 1 << 28
)

// Picture is a decoded image: one frame for still images, several for animations.
type Picture struct {
	Format Format
	Frames []image.Image // every frame is a full canvas of the same size
	Delays []int         // per-frame delay in milliseconds (animations only)
	// LoopCount is how many times the animation plays; 0 means forever.
	LoopCount int
	ICC       []byte // embedded ICC color profile, if any
}

// Bounds returns the size of the canvas.
func (p *Picture) Bounds() image.Rectangle { return p.Frames[0].Bounds() }

// Animated reports whether the picture has more than one frame.
func (p *Picture) Animated() bool { return len(p.Frames) > 1 }

// OpenImage opens an image file and returns its first frame. The format is
// detected from the file's contents, falling back to its extension.
func OpenImage(filename string) (image.Image, error) {
	pic, err := Open(filename)
	if err != nil {
		return nil, err
	}
	return pic.Frames[0], nil
}

// Open reads and decodes an image file, keeping every animation frame.
func Open(filename string) (*Picture, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("failed to open file: %w", err)
	}
	format, ok := sniffFormat(data)
	if !ok {
		format, err = FormatFromPath(filename)
		if err != nil {
			return nil, fmt.Errorf("unrecognized image data in %s: %w", filename, err)
		}
	}
	return Decode(data, format)
}

// Decode decodes image data of the given format.
func Decode(data []byte, format Format) (*Picture, error) {
	info, known := formats[format]
	if !known {
		return nil, fmt.Errorf("unsupported image format: %s", format)
	}
	if !info.canDecode {
		if format == FormatHEIC {
			return nil, errNoHEICDecode()
		}
		return nil, fmt.Errorf("reading %s images is not supported", formatName(format))
	}
	if err := checkInputSize(data, format); err != nil {
		return nil, err
	}

	pic, err := decode(data, format)
	if err != nil {
		return nil, fmt.Errorf("failed to decode %s image: %w", formatName(format), err)
	}
	if len(pic.Frames) == 0 {
		return nil, fmt.Errorf("failed to decode %s image: no frames", formatName(format))
	}
	pic.Format = format
	return pic, nil
}

func errNoHEICDecode() error {
	_, err := decodeHEIC(nil)
	return err
}

func decode(data []byte, format Format) (*Picture, error) {
	r := bytes.NewReader(data)
	still := func(img image.Image, err error) (*Picture, error) {
		if err != nil {
			return nil, err
		}
		return &Picture{Frames: []image.Image{img}}, nil
	}

	switch format {
	case FormatJPEG:
		img, err := imaging.Decode(r, imaging.AutoOrientation(true))
		if err != nil {
			return nil, err
		}
		return &Picture{Frames: []image.Image{img}, ICC: jpegICC(data)}, nil
	case FormatPNG:
		img, err := imaging.Decode(r)
		if err != nil {
			return nil, err
		}
		return &Picture{Frames: []image.Image{img}, ICC: pngICC(data)}, nil
	case FormatGIF:
		return decodeGIF(r)
	case FormatBMP:
		return still(bmp.Decode(r))
	case FormatTIFF:
		return still(tiff.Decode(r))
	case FormatWebP:
		// DecodeAll returns RGBA frames; the single-image path returns
		// limited-range YCbCr that Go converts as full-range, washing out colors.
		anim, err := webp.DecodeAll(r, webp.Options{AutoRotate: true})
		if err != nil {
			return nil, err
		}
		return &Picture{Frames: anim.Image, Delays: anim.Delay, LoopCount: anim.LoopCount}, nil
	case FormatAVIF:
		anim, err := avif.DecodeAll(r, avif.Options{AutoRotate: true})
		if err != nil {
			return nil, err
		}
		delays := make([]int, len(anim.Delay))
		for i, d := range anim.Delay {
			delays[i] = int(math.Round(d * 1000))
		}
		return &Picture{Frames: anim.Image, Delays: delays, LoopCount: anim.LoopCount}, nil
	case FormatJXL:
		return still(jpegxl.Decode(r))
	case FormatHEIC:
		return still(decodeHEIC(data))
	case FormatICO:
		return decodeICO(r)
	case FormatICNS:
		return still(icns.Decode(r))
	}
	return nil, fmt.Errorf("unsupported image format: %s", format)
}

// decodeICO returns the largest image stored in the icon.
func decodeICO(r io.Reader) (*Picture, error) {
	imgs, err := ico.DecodeAll(r)
	if err != nil {
		return nil, err
	}
	if len(imgs) == 0 {
		return nil, fmt.Errorf("icon contains no images")
	}
	best := imgs[0]
	for _, img := range imgs[1:] {
		if b := img.Bounds(); b.Dx()*b.Dy() > best.Bounds().Dx()*best.Bounds().Dy() {
			best = img
		}
	}
	return &Picture{Frames: []image.Image{best}}, nil
}

// decodeGIF composites every frame onto a full canvas, honoring each frame's
// disposal method, so frames can be resized and re-encoded independently.
func decodeGIF(r io.Reader) (*Picture, error) {
	g, err := gif.DecodeAll(r)
	if err != nil {
		return nil, err
	}
	bounds := image.Rect(0, 0, g.Config.Width, g.Config.Height)
	if bounds.Empty() && len(g.Image) > 0 {
		bounds = g.Image[0].Bounds()
	}
	canvas := image.NewNRGBA(bounds)
	pic := &Picture{}
	for i, frame := range g.Image {
		var saved *image.NRGBA
		disposal := byte(0)
		if i < len(g.Disposal) {
			disposal = g.Disposal[i]
		}
		if disposal == gif.DisposalPrevious {
			saved = imaging.Clone(canvas)
		}
		draw.Draw(canvas, frame.Bounds(), frame, frame.Bounds().Min, draw.Over)
		pic.Frames = append(pic.Frames, imaging.Clone(canvas))
		delay := 0
		if i < len(g.Delay) {
			delay = g.Delay[i] * 10
		}
		pic.Delays = append(pic.Delays, delay)

		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, frame.Bounds(), image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			canvas = saved
		}
	}
	// GIF: 0 loops forever, -1 plays once, n repeats n extra times.
	switch {
	case g.LoopCount == 0:
		pic.LoopCount = 0
	case g.LoopCount < 0:
		pic.LoopCount = 1
	default:
		pic.LoopCount = g.LoopCount + 1
	}
	if len(pic.Frames) == 1 {
		pic.Delays = nil
	}
	return pic, nil
}

// checkInputSize rejects images whose header declares more pixels than MaxPixels,
// before the full decode allocates them.
func checkInputSize(data []byte, format Format) error {
	cfg, err := decodeConfig(data, format)
	if err != nil {
		// Leave reporting malformed data to the decoder itself.
		return nil
	}
	return checkDims("input image", cfg.Width, cfg.Height)
}

func decodeConfig(data []byte, format Format) (image.Config, error) {
	r := bytes.NewReader(data)
	switch format {
	case FormatJPEG, FormatPNG, FormatGIF:
		cfg, _, err := image.DecodeConfig(r)
		return cfg, err
	case FormatBMP:
		return bmp.DecodeConfig(r)
	case FormatTIFF:
		return tiff.DecodeConfig(r)
	case FormatWebP:
		return webp.DecodeConfig(r)
	case FormatAVIF:
		return avif.DecodeConfig(r)
	case FormatJXL:
		return jpegxl.DecodeConfig(r)
	case FormatHEIC:
		return heicConfig(data)
	}
	return image.Config{}, fmt.Errorf("no config decoder for %s", format)
}

func checkDims(what string, w, h int) error {
	if w > MaxDimension || h > MaxDimension || w*h > MaxPixels {
		return fmt.Errorf("%s is too large (%dx%d): pixr handles at most %d pixels per side and %d megapixels",
			what, w, h, MaxDimension, MaxPixels/1_000_000)
	}
	return nil
}

func formatName(f Format) string {
	switch f {
	case FormatJPEG:
		return "JPEG"
	case FormatPNG:
		return "PNG"
	case FormatGIF:
		return "GIF"
	case FormatBMP:
		return "BMP"
	case FormatTIFF:
		return "TIFF"
	case FormatWebP:
		return "WebP"
	case FormatAVIF:
		return "AVIF"
	case FormatHEIC:
		return "HEIC/HEIF"
	case FormatJXL:
		return "JPEG XL"
	case FormatICO:
		return "ICO"
	case FormatICNS:
		return "ICNS"
	case FormatJP2:
		return "JPEG 2000"
	}
	return string(f)
}

// opaque reports whether every pixel of img is fully opaque.
func opaque(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}
