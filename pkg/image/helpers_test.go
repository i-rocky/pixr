package image

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/disintegration/imaging"
)

func fixture(name string) string { return filepath.Join("testdata", name) }

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(fixture(name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func openFixture(t *testing.T, name string) *Picture {
	t.Helper()
	pic, err := Open(fixture(name))
	if err != nil {
		t.Fatalf("Open(%s): %v", name, err)
	}
	return pic
}

func refImage(t *testing.T) image.Image { return openFixture(t, "ref.png").Frames[0] }

// rmse is the root-mean-square difference of two images' premultiplied RGBA
// values, normalized to 0..1. Different sizes are a test failure.
func rmse(t *testing.T, a, b image.Image) float64 {
	t.Helper()
	if a.Bounds().Size() != b.Bounds().Size() {
		t.Fatalf("size mismatch: %v vs %v", a.Bounds().Size(), b.Bounds().Size())
	}
	na, nb := imaging.Clone(a), imaging.Clone(b)
	var sum float64
	for i := 0; i < len(na.Pix); i += 4 {
		aa, ab := float64(na.Pix[i+3])/255, float64(nb.Pix[i+3])/255
		for c := 0; c < 3; c++ {
			d := float64(na.Pix[i+c])*aa - float64(nb.Pix[i+c])*ab
			sum += d * d
		}
		d := float64(na.Pix[i+3]) - float64(nb.Pix[i+3])
		sum += d * d
	}
	return math.Sqrt(sum/float64(len(na.Pix))) / 255
}

func nrgbaAt(img image.Image, x, y int) color.NRGBA {
	return color.NRGBAModel.Convert(img.At(img.Bounds().Min.X+x, img.Bounds().Min.Y+y)).(color.NRGBA)
}

func near(a, b color.NRGBA, tol int) bool {
	d := func(x, y uint8) bool { return math.Abs(float64(x)-float64(y)) <= float64(tol) }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && d(a.A, b.A)
}

// solid returns a w x h image filled with c.
func solid(w, h int, c color.NRGBA) *image.NRGBA { return imaging.New(w, h, c) }

// process runs Process on a fixture into a temp dir and returns the output path.
func process(t *testing.T, input, outName string, opts ProcessOptions) (string, *Result) {
	t.Helper()
	out := filepath.Join(t.TempDir(), outName)
	res, err := Process(input, out, opts)
	if err != nil {
		t.Fatalf("Process(%s -> %s): %v", input, outName, err)
	}
	return out, res
}

func opts(mod func(*ProcessOptions)) ProcessOptions {
	o := DefaultOptions()
	if mod != nil {
		mod(&o)
	}
	return o
}

func sniffFile(t *testing.T, path string) Format {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, ok := sniffFormat(b)
	if !ok {
		t.Fatalf("%s: unrecognized output data % x", path, b[:min(16, len(b))])
	}
	return f
}

func openPath(t *testing.T, path string) *Picture {
	t.Helper()
	pic, err := Open(path)
	if err != nil {
		t.Fatalf("Open(%s): %v", path, err)
	}
	return pic
}
