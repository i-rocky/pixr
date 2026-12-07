package image

import (
	"encoding/binary"
	"io"
	"strings"
	"unicode/utf16"
)

// Info describes an image as pixr reads it.
type Info struct {
	Source string `json:"source"`
	Format Format `json:"format"`
	// Width and Height are the displayed size, after EXIF/HEIF orientation.
	Width  int `json:"width"`
	Height int `json:"height"`
	Frames int `json:"frames"`
	// DurationMS is the total animation time (animations only).
	DurationMS int `json:"duration_ms,omitempty"`
	// Loops is how many times an animation plays; 0 means forever.
	Loops int `json:"loops,omitempty"`
	// Transparent reports whether any pixel is not fully opaque.
	Transparent bool `json:"transparent"`
	// ColorProfile is the embedded ICC profile's description ("" if none).
	ColorProfile string `json:"color_profile,omitempty"`
	ICCBytes     int    `json:"icc_bytes,omitempty"`
	Bytes        int    `json:"bytes"`
}

// Inspect reads an image from a file, standard input ("-") or a URL and
// describes it.
func Inspect(name string, stdin io.Reader) (*Info, error) {
	data, err := ReadSource(name, stdin)
	if err != nil {
		return nil, err
	}
	pic, err := decodeSource(name, data)
	if err != nil {
		return nil, err
	}
	b := pic.Bounds()
	info := &Info{
		Source: name, Format: pic.Format, Width: b.Dx(), Height: b.Dy(),
		Frames: len(pic.Frames), Bytes: len(data), ICCBytes: len(pic.ICC),
	}
	if pic.Animated() {
		for _, d := range pic.Delays {
			info.DurationMS += d
		}
		info.Loops = pic.LoopCount
	}
	for _, f := range pic.Frames {
		if !opaque(f) {
			info.Transparent = true
			break
		}
	}
	if len(pic.ICC) > 0 {
		info.ColorProfile = iccDescription(pic.ICC)
		if info.ColorProfile == "" {
			info.ColorProfile = "embedded (no description)"
		}
	}
	return info, nil
}

// iccDescription returns the profile description ('desc' tag) of an ICC
// profile, for both v2 (textDescriptionType) and v4 (multiLocalizedUnicodeType).
func iccDescription(icc []byte) string {
	if len(icc) < 132 {
		return ""
	}
	be := binary.BigEndian
	count := int(be.Uint32(icc[128:]))
	for i := 0; i < count && 132+12*(i+1) <= len(icc); i++ {
		e := icc[132+12*i:]
		if string(e[:4]) != "desc" {
			continue
		}
		off, size := int(be.Uint32(e[4:])), int(be.Uint32(e[8:]))
		if off < 0 || size < 12 || off+size > len(icc) || off+size < off {
			return ""
		}
		tag := icc[off : off+size]
		switch string(tag[:4]) {
		case "desc":
			n := int(be.Uint32(tag[8:]))
			if n <= 0 || 12+n > len(tag) {
				return ""
			}
			return strings.TrimRight(string(tag[12:12+n]), "\x00 ")
		case "mluc":
			if len(tag) < 28 {
				return ""
			}
			length, start := int(be.Uint32(tag[20:])), int(be.Uint32(tag[24:]))
			if start < 0 || length < 0 || start+length > len(tag) {
				return ""
			}
			raw := tag[start : start+length]
			u := make([]uint16, len(raw)/2)
			for j := range u {
				u[j] = be.Uint16(raw[2*j:])
			}
			return strings.TrimRight(string(utf16.Decode(u)), "\x00 ")
		}
		return ""
	}
	return ""
}
