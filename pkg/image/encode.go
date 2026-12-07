package image

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"

	"github.com/disintegration/imaging"
	"github.com/ericpauley/go-quantize/quantize"
	"github.com/gen2brain/avif"
	"github.com/gen2brain/jpegxl"
	"github.com/gen2brain/webp"
	"github.com/jackmordaunt/icns"
	bmp "github.com/sergeymakinen/go-bmp"
	ico "github.com/sergeymakinen/go-ico"
	"golang.org/x/image/tiff"
)

// icoSizes are the standard icon sizes written alongside the requested one.
var icoSizes = []int{16, 24, 32, 48, 64, 128, 256}

// encode writes pic to w. Frames must already be resized and flattened as needed.
func encode(w io.Writer, pic *Picture, format Format, opts ProcessOptions) error {
	first := pic.Frames[0]
	switch format {
	case FormatJPEG:
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, first, &jpeg.Options{Quality: opts.Quality}); err != nil {
			return err
		}
		_, err := w.Write(embedJPEGICC(buf.Bytes(), pic.ICC))
		return err
	case FormatPNG:
		var buf bytes.Buffer
		if err := png.Encode(&buf, first); err != nil {
			return err
		}
		_, err := w.Write(embedPNGICC(buf.Bytes(), pic.ICC))
		return err
	case FormatGIF:
		return encodeGIF(w, pic)
	case FormatBMP:
		return bmp.Encode(w, first)
	case FormatTIFF:
		return tiff.Encode(w, first, &tiff.Options{Compression: tiff.Deflate, Predictor: true})
	case FormatWebP:
		o := webp.Options{Quality: opts.Quality, Lossless: opts.Lossless, Method: 4, Exact: opts.Lossless}
		if pic.Animated() {
			return webp.EncodeAll(w, &webp.WEBP{Image: pic.Frames, Delay: pic.Delays, LoopCount: pic.LoopCount}, o)
		}
		return webp.Encode(w, first, o)
	case FormatAVIF:
		o := avif.Options{Quality: opts.Quality, QualityAlpha: opts.Quality, Speed: 8, Lossless: opts.Lossless}
		if pic.Animated() {
			delays := make([]float64, len(pic.Delays))
			for i, d := range pic.Delays {
				delays[i] = float64(d) / 1000
			}
			return avif.EncodeAll(w, &avif.AVIF{Image: pic.Frames, Delay: delays, LoopCount: pic.LoopCount}, o)
		}
		return avif.Encode(w, first, o)
	case FormatJXL:
		return jpegxl.Encode(w, first, jpegxl.Options{Quality: opts.Quality, Lossless: opts.Lossless, Effort: 7})
	case FormatICO:
		return encodeICO(w, first)
	case FormatICNS:
		return icns.NewEncoder(w).WithAlgorithm(icns.Lanczos3).Encode(first)
	}
	return fmt.Errorf("writing %s images is not supported", formatName(format))
}

// encodeICO writes the image plus every smaller standard icon size, so the
// icon looks sharp wherever the OS shows it.
func encodeICO(w io.Writer, img image.Image) error {
	b := img.Bounds()
	imgs := []image.Image{img}
	if b.Dx() == b.Dy() {
		for i := len(icoSizes) - 1; i >= 0; i-- {
			if s := icoSizes[i]; s < b.Dx() {
				imgs = append(imgs, imaging.Resize(img, s, s, imaging.Lanczos))
			}
		}
	}
	return ico.EncodeAll(w, imgs)
}

// encodeGIF builds an adaptive (median cut) palette per frame and dithers
// with Floyd-Steinberg. Frames with transparency reserve a transparent entry.
func encodeGIF(w io.Writer, pic *Picture) error {
	g := &gif.GIF{LoopCount: gifLoopCount(pic.LoopCount)}
	for i, frame := range pic.Frames {
		b := frame.Bounds()
		hasAlpha := !opaque(frame)
		q := quantize.MedianCutQuantizer{AddTransparent: hasAlpha}
		pal := q.Quantize(make(color.Palette, 0, 256), frame)
		p := image.NewPaletted(b, pal)
		draw.FloydSteinberg.Draw(p, b, frame, b.Min)
		if hasAlpha {
			transparent := uint8(len(pal) - 1)
			for j, c := range pal {
				if _, _, _, a := c.RGBA(); a == 0 {
					transparent = uint8(j)
					break
				}
			}
			// GIF transparency is on or off: mostly transparent pixels become
			// transparent, everything else stays opaque.
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					if _, _, _, a := frame.At(x, y).RGBA(); a < 0x8000 {
						p.SetColorIndex(x, y, transparent)
					} else if p.ColorIndexAt(x, y) == transparent {
						p.SetColorIndex(x, y, nearestOpaque(pal, frame.At(x, y), transparent))
					}
				}
			}
		}
		g.Image = append(g.Image, p)
		delay := 0
		if i < len(pic.Delays) {
			delay = int(math.Round(float64(pic.Delays[i]) / 10))
		}
		g.Delay = append(g.Delay, delay)
		g.Disposal = append(g.Disposal, gif.DisposalBackground)
	}
	return gif.EncodeAll(w, g)
}

// nearestOpaque returns the palette index closest to c, skipping skip.
func nearestOpaque(pal color.Palette, c color.Color, skip uint8) uint8 {
	cr, cg, cb, _ := color.NRGBAModel.Convert(c).RGBA()
	best, bestDist := uint8(0), uint64(math.MaxUint64)
	for i, pc := range pal {
		if uint8(i) == skip {
			continue
		}
		pr, pg, pb, _ := pc.RGBA()
		d := sq(cr, pr) + sq(cg, pg) + sq(cb, pb)
		if d < bestDist {
			best, bestDist = uint8(i), d
		}
	}
	return best
}

func sq(a, b uint32) uint64 {
	d := int64(a) - int64(b)
	return uint64(d * d)
}

// gifLoopCount converts "plays n times, 0 = forever" to GIF's convention.
func gifLoopCount(loops int) int {
	switch {
	case loops <= 0:
		return 0
	case loops == 1:
		return -1
	default:
		return loops - 1
	}
}
