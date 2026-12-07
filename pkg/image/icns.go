package image

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"io"

	"github.com/disintegration/imaging"
)

// icnsTypes lists the PNG-based ICNS entry types by pixel size, as iconutil
// writes them: every 1x and @2x slot from 16x16 to 512x512@2x.
var icnsTypes = []struct {
	size  int
	types []string
}{
	{16, []string{"icp4"}},          // 16x16
	{32, []string{"icp5", "ic11"}},  // 32x32, 16x16@2x
	{64, []string{"icp6", "ic12"}},  // 64x64, 32x32@2x
	{128, []string{"ic07"}},         // 128x128
	{256, []string{"ic08", "ic13"}}, // 256x256, 128x128@2x
	{512, []string{"ic09", "ic14"}}, // 512x512, 256x256@2x
	{1024, []string{"ic10"}},        // 512x512@2x
}

// EncodeICNS writes a square image as an ICNS file holding every standard
// size up to the image's own (which must be at least 16x16).
func EncodeICNS(w io.Writer, img image.Image) error {
	b := img.Bounds()
	if b.Dx() != b.Dy() {
		return fmt.Errorf("ICNS icons must be square (got %dx%d)", b.Dx(), b.Dy())
	}
	if b.Dx() < 16 {
		return fmt.Errorf("ICNS icons must be at least 16x16 (got %dx%d)", b.Dx(), b.Dy())
	}
	var body bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	for _, e := range icnsTypes {
		if e.size > b.Dx() {
			break
		}
		var data bytes.Buffer
		scaled := image.Image(img)
		if e.size != b.Dx() {
			scaled = imaging.Resize(img, e.size, e.size, imaging.Lanczos)
		}
		if err := enc.Encode(&data, scaled); err != nil {
			return err
		}
		for _, t := range e.types {
			body.WriteString(t)
			_ = binary.Write(&body, binary.BigEndian, uint32(8+data.Len()))
			body.Write(data.Bytes())
		}
	}
	header := make([]byte, 8)
	copy(header, "icns")
	binary.BigEndian.PutUint32(header[4:], uint32(8+body.Len()))
	if _, err := w.Write(header); err != nil {
		return err
	}
	_, err := w.Write(body.Bytes())
	return err
}

// icnsEntries lists the entry types and sizes in an ICNS file (for tests and
// diagnostics).
func icnsEntries(data []byte) (map[string]int, error) {
	if len(data) < 8 || string(data[:4]) != "icns" {
		return nil, fmt.Errorf("not an ICNS file")
	}
	total := int(binary.BigEndian.Uint32(data[4:]))
	if total != len(data) {
		return nil, fmt.Errorf("ICNS length %d, file has %d bytes", total, len(data))
	}
	out := map[string]int{}
	for off := 8; off < len(data); {
		if off+8 > len(data) {
			return nil, fmt.Errorf("truncated entry at %d", off)
		}
		t, n := string(data[off:off+4]), int(binary.BigEndian.Uint32(data[off+4:]))
		if n < 8 || off+n > len(data) {
			return nil, fmt.Errorf("bad entry %q length %d", t, n)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data[off+8 : off+n]))
		if err != nil {
			return nil, fmt.Errorf("entry %q: %w", t, err)
		}
		out[t] = cfg.Width
		off += n
	}
	return out, nil
}

// decodeICNS returns the largest PNG image in an ICNS file. Every entry is
// skipped by its length, so unknown entries (TOC, icnV, info, legacy RLE
// bitmaps and masks, ARGB, JPEG 2000) never derail the parse.
func decodeICNS(data []byte) (image.Image, error) {
	_, entry, err := largestICNSPNG(data)
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(entry))
}

func icnsConfig(data []byte) (image.Config, error) {
	cfg, _, err := largestICNSPNG(data)
	return cfg, err
}

func largestICNSPNG(data []byte) (image.Config, []byte, error) {
	if len(data) < 8 || string(data[:4]) != "icns" {
		return image.Config{}, nil, fmt.Errorf("not an ICNS file")
	}
	end := min(int(binary.BigEndian.Uint32(data[4:])), len(data))
	var best []byte
	var bestCfg image.Config
	for off := 8; off+8 <= end; {
		n := int(binary.BigEndian.Uint32(data[off+4:]))
		if n < 8 || off+n > end {
			break // truncated: use what was read so far
		}
		payload := data[off+8 : off+n]
		if bytes.HasPrefix(payload, []byte("\x89PNG\r\n\x1a\n")) {
			if cfg, err := png.DecodeConfig(bytes.NewReader(payload)); err == nil && cfg.Width > bestCfg.Width {
				best, bestCfg = payload, cfg
			}
		}
		off += n
	}
	if best == nil {
		return image.Config{}, nil, fmt.Errorf("the ICNS file has no PNG images (older ICNS encodings are not supported)")
	}
	return bestCfg, best, nil
}
