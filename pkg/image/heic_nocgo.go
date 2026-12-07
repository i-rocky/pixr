//go:build !cgo

package image

import (
	"errors"
	"image"
)

const heicSupported = false

var errNoHEIC = errors.New("HEIC/HEIF decoding is not available in this build (it was built without cgo)")

func decodeHEIC([]byte) (image.Image, error) { return nil, errNoHEIC }

func heicConfig([]byte) (image.Config, error) { return image.Config{}, errNoHEIC }
