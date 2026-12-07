package image

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
)

// Format identifies an image file format.
type Format string

const (
	FormatJPEG Format = "jpeg"
	FormatPNG  Format = "png"
	FormatGIF  Format = "gif"
	FormatBMP  Format = "bmp"
	FormatTIFF Format = "tiff"
	FormatWebP Format = "webp"
	FormatAVIF Format = "avif"
	FormatHEIC Format = "heic"
	FormatJXL  Format = "jxl"
	FormatICO  Format = "ico"
	FormatICNS Format = "icns"
	FormatJP2  Format = "jp2"
)

type formatInfo struct {
	canDecode bool
	canEncode bool
	// alpha reports whether the encoded file keeps an alpha channel.
	alpha bool
	// animated reports whether the encoder writes multiple frames.
	animated bool
	// lossy reports whether --quality affects the encoder.
	lossy bool
	// maxDim is the largest width or height the format can store (0 = no limit beyond MaxDimension).
	maxDim int
}

var formats = map[Format]formatInfo{
	FormatJPEG: {canDecode: true, canEncode: true, lossy: true, maxDim: 65535},
	FormatPNG:  {canDecode: true, canEncode: true, alpha: true},
	FormatGIF:  {canDecode: true, canEncode: true, alpha: true, animated: true, maxDim: 65535},
	FormatBMP:  {canDecode: true, canEncode: true},
	FormatTIFF: {canDecode: true, canEncode: true, alpha: true},
	FormatWebP: {canDecode: true, canEncode: true, alpha: true, animated: true, lossy: true, maxDim: 16383},
	FormatAVIF: {canDecode: true, canEncode: true, alpha: true, animated: true, lossy: true},
	FormatHEIC: {canDecode: heicSupported},
	FormatJXL:  {canDecode: true, canEncode: true, alpha: true, lossy: true},
	FormatICO:  {canDecode: true, canEncode: true, alpha: true, maxDim: 256},
	FormatICNS: {canDecode: true, canEncode: true, alpha: true, maxDim: 1024},
	FormatJP2:  {},
}

var extensions = map[string]Format{
	"jpg": FormatJPEG, "jpeg": FormatJPEG, "jpe": FormatJPEG, "jfif": FormatJPEG,
	"png": FormatPNG,
	"gif": FormatGIF,
	"bmp": FormatBMP,
	"tif": FormatTIFF, "tiff": FormatTIFF,
	"webp": FormatWebP,
	"avif": FormatAVIF,
	"heic": FormatHEIC, "heif": FormatHEIC,
	"jxl":  FormatJXL,
	"ico":  FormatICO,
	"icns": FormatICNS,
	"jp2":  FormatJP2, "j2k": FormatJP2, "jpx": FormatJP2,
}

// ParseFormat maps a format name or file extension (with or without a dot) to a Format.
func ParseFormat(name string) (Format, error) {
	key := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "."))
	if f, ok := extensions[key]; ok {
		return f, nil
	}
	return "", fmt.Errorf("unsupported image format: %q", name)
}

// FormatFromPath returns the format implied by a file's extension.
func FormatFromPath(path string) (Format, error) {
	ext := filepath.Ext(path)
	if ext == "" {
		return "", fmt.Errorf("cannot determine format of %q: it has no file extension (use --format)", path)
	}
	return ParseFormat(ext)
}

// sniffFormat identifies a format from the file's leading bytes.
func sniffFormat(b []byte) (Format, bool) {
	has := func(off int, sig string) bool {
		return len(b) >= off+len(sig) && string(b[off:off+len(sig)]) == sig
	}
	switch {
	case has(0, "\xff\xd8\xff"):
		return FormatJPEG, true
	case has(0, "\x89PNG\r\n\x1a\n"):
		return FormatPNG, true
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return FormatGIF, true
	case has(0, "BM"):
		return FormatBMP, true
	case has(0, "II*\x00"), has(0, "MM\x00*"):
		return FormatTIFF, true
	case has(0, "RIFF") && has(8, "WEBP"):
		return FormatWebP, true
	case has(0, "\x00\x00\x01\x00"):
		return FormatICO, true
	case has(0, "icns"):
		return FormatICNS, true
	case has(0, "\xff\x0a"), has(0, "\x00\x00\x00\x0cJXL \r\n\x87\n"):
		return FormatJXL, true
	case has(0, "\x00\x00\x00\x0cjP  \r\n\x87\n"), has(0, "\xff\x4f\xff\x51"):
		return FormatJP2, true
	case has(4, "ftyp"):
		return sniffISOBMFF(b)
	}
	return "", false
}

// sniffISOBMFF tells AVIF from HEIC by the brands in the ftyp box.
func sniffISOBMFF(b []byte) (Format, bool) {
	if len(b) < 16 {
		return "", false
	}
	size := int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
	if size < 16 || size > len(b) {
		size = min(len(b), 64)
	}
	brands := [][]byte{b[8:12]}
	for off := 16; off+4 <= size; off += 4 {
		brands = append(brands, b[off:off+4])
	}
	isHEIC := false
	for _, br := range brands {
		switch string(br) {
		case "avif", "avis":
			return FormatAVIF, true
		case "heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs":
			isHEIC = true
		}
	}
	if isHEIC || bytes.Equal(b[8:12], []byte("mif1")) || bytes.Equal(b[8:12], []byte("msf1")) {
		return FormatHEIC, true
	}
	return "", false
}

// UsesQuality reports whether --quality affects the encoder for f.
func UsesQuality(f Format) bool { return formats[f].lossy }

// SupportsLossless reports whether f has a lossless mode selectable with --lossless.
func SupportsLossless(f Format) bool {
	return f == FormatWebP || f == FormatAVIF || f == FormatJXL
}

// Ext is the usual file extension of a format, without the dot.
func Ext(f Format) string {
	switch f {
	case FormatJPEG:
		return "jpg"
	case FormatHEIC:
		return "heic"
	}
	return string(f)
}

// IsImageFile reports whether path has an extension pixr can read.
func IsImageFile(path string) bool {
	f, err := FormatFromPath(path)
	return err == nil && formats[f].canDecode
}
