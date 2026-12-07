package image

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"io"
	"sort"
)

// ICC profiles are carried from JPEG/PNG input to JPEG/PNG output so that
// wide-gamut photos (for example Display P3) keep their colors. pixr does no
// color conversion; it keeps the pixels and the profile that describes them.

const iccSigJPEG = "ICC_PROFILE\x00"

// jpegICC reassembles an ICC profile from a JPEG's APP2 segments.
func jpegICC(data []byte) []byte {
	type chunk struct {
		seq  int
		data []byte
	}
	var chunks []chunk
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xff {
			return nil
		}
		marker := data[i+1]
		if marker == 0xd8 || (marker >= 0xd0 && marker <= 0xd7) || marker == 0x01 || marker == 0xff {
			i += 2
			continue
		}
		if marker == 0xda || marker == 0xd9 { // start of scan / end of image
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[i+2:]))
		if segLen < 2 || i+2+segLen > len(data) {
			return nil
		}
		seg := data[i+4 : i+2+segLen]
		if marker == 0xe2 && len(seg) > 14 && string(seg[:12]) == iccSigJPEG {
			chunks = append(chunks, chunk{seq: int(seg[12]), data: seg[14:]})
		}
		i += 2 + segLen
	}
	if len(chunks) == 0 {
		return nil
	}
	sort.Slice(chunks, func(a, b int) bool { return chunks[a].seq < chunks[b].seq })
	var out []byte
	for _, c := range chunks {
		out = append(out, c.data...)
	}
	return out
}

// embedJPEGICC inserts the profile as APP2 segments right after SOI.
func embedJPEGICC(jpeg, icc []byte) []byte {
	if len(icc) == 0 || len(jpeg) < 2 {
		return jpeg
	}
	const maxChunk = 65535 - 2 - 14
	n := (len(icc) + maxChunk - 1) / maxChunk
	if n > 255 {
		return jpeg
	}
	var buf bytes.Buffer
	buf.Write(jpeg[:2])
	for i := 0; i < n; i++ {
		part := icc[i*maxChunk : min((i+1)*maxChunk, len(icc))]
		buf.Write([]byte{0xff, 0xe2})
		_ = binary.Write(&buf, binary.BigEndian, uint16(2+14+len(part)))
		buf.WriteString(iccSigJPEG)
		buf.Write([]byte{byte(i + 1), byte(n)})
		buf.Write(part)
	}
	buf.Write(jpeg[2:])
	return buf.Bytes()
}

// pngICC returns the decompressed profile from a PNG's iCCP chunk.
func pngICC(data []byte) []byte {
	const sigLen = 8
	for i := sigLen; i+8 <= len(data); {
		n := int(binary.BigEndian.Uint32(data[i:]))
		typ := string(data[i+4 : i+8])
		if n < 0 || i+12+n > len(data) {
			return nil
		}
		body := data[i+8 : i+8+n]
		switch typ {
		case "iCCP":
			nul := bytes.IndexByte(body, 0)
			if nul < 0 || nul+2 > len(body) || body[nul+1] != 0 {
				return nil
			}
			zr, err := zlib.NewReader(bytes.NewReader(body[nul+2:]))
			if err != nil {
				return nil
			}
			defer zr.Close()
			icc, err := io.ReadAll(io.LimitReader(zr, 64<<20))
			if err != nil {
				return nil
			}
			return icc
		case "IDAT", "IEND":
			return nil
		}
		i += 12 + n
	}
	return nil
}

// embedPNGICC inserts an iCCP chunk after IHDR.
func embedPNGICC(png, icc []byte) []byte {
	const ihdrEnd = 8 + 8 + 13 + 4
	if len(icc) == 0 || len(png) < ihdrEnd || string(png[12:16]) != "IHDR" {
		return png
	}
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, zlib.BestCompression)
	_, _ = zw.Write(icc)
	_ = zw.Close()

	body := append([]byte("ICC Profile\x00\x00"), z.Bytes()...)
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(body)))
	chunk.WriteString("iCCP")
	chunk.Write(body)
	crc := crc32.NewIEEE()
	crc.Write([]byte("iCCP"))
	crc.Write(body)
	_ = binary.Write(&chunk, binary.BigEndian, crc.Sum32())

	out := make([]byte, 0, len(png)+chunk.Len())
	out = append(out, png[:ihdrEnd]...)
	out = append(out, chunk.Bytes()...)
	return append(out, png[ihdrEnd:]...)
}
