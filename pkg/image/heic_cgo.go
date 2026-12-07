//go:build cgo

package image

import (
	"bytes"
	"fmt"
	"image"

	"github.com/disintegration/imaging"
	"github.com/jdeng/goheif"
	"github.com/jdeng/goheif/heif"
	"github.com/jdeng/goheif/heif/bmff"
)

const heicSupported = true

func decodeHEIC(data []byte) (image.Image, error) {
	img, err := goheif.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return applyHEIFTransforms(data, img)
}

func heicConfig(data []byte) (image.Config, error) {
	return goheif.DecodeConfig(bytes.NewReader(data))
}

// applyHEIFTransforms applies the primary item's irot and imir properties,
// in that order, as the HEIF spec requires. goheif returns the coded pixels
// without them, which leaves phone photos sideways.
func applyHEIFTransforms(data []byte, img image.Image) (image.Image, error) {
	item, err := heif.Open(bytes.NewReader(data)).PrimaryItem()
	if err != nil {
		return nil, fmt.Errorf("read HEIF properties: %w", err)
	}
	out := img
	switch item.Rotations() {
	case 1:
		out = imaging.Rotate90(out)
	case 2:
		out = imaging.Rotate180(out)
	case 3:
		out = imaging.Rotate270(out)
	}
	for _, p := range item.Properties {
		if m, ok := p.(*bmff.ImageMirror); ok {
			// Same convention as libheif: axis 0 flips top-bottom, 1 flips left-right.
			if m.Mirror == 0 {
				out = imaging.FlipV(out)
			} else {
				out = imaging.FlipH(out)
			}
		}
	}
	return out, nil
}
