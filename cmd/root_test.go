package cmd

import (
	"bytes"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pimage "github.com/i-rocky/pixr/pkg/image"
)

var refPNG = filepath.Join("..", "pkg", "image", "testdata", "ref.png")

// execute runs the pixr command with args and returns stdout, stderr and the error.
func execute(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	cmd := NewRootCommand()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), stderr.String(), err
}

func outputSize(t *testing.T, path string) (int, int) {
	t.Helper()
	img, err := pimage.OpenImage(path)
	if err != nil {
		t.Fatalf("open output: %v", err)
	}
	return img.Bounds().Dx(), img.Bounds().Dy()
}

func TestSizeFlags(t *testing.T) {
	tests := []struct {
		args         []string
		wantW, wantH int
	}{
		{nil, 96, 64}, // no size: keep the original
		{[]string{"-w", "48"}, 48, 32},
		{[]string{"-H", "128"}, 192, 128},
		{[]string{"-w", "200", "-H", "50"}, 200, 50},
		{[]string{"-s", "300x100"}, 300, 100},
		{[]string{"-s", "48x"}, 48, 32},
		{[]string{"-s", "x32"}, 48, 32},
		{[]string{"-s", "300X100"}, 300, 100},
		{[]string{"-s", "200x200", "-m", "fill"}, 200, 200},
		{[]string{"-s", "200x200", "-m", "stretch"}, 200, 200},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out.png")
			stdout, stderr, err := execute(t, append([]string{refPNG, out}, tt.args...)...)
			if err != nil {
				t.Fatalf("error: %v (stderr %q)", err, stderr)
			}
			if w, h := outputSize(t, out); w != tt.wantW || h != tt.wantH {
				t.Errorf("output %dx%d, want %dx%d", w, h, tt.wantW, tt.wantH)
			}
			if !strings.HasPrefix(stdout, "Wrote "+out) {
				t.Errorf("stdout = %q", stdout)
			}
			if stderr != "" {
				t.Errorf("stderr = %q", stderr)
			}
		})
	}
}

func TestInputOutputForms(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.png")
	forms := [][]string{
		{refPNG, out},
		{"-i", refPNG, "-o", out},
		{"-i", refPNG, out},
		{"-o", out, refPNG},
	}
	for _, args := range forms {
		_ = os.Remove(out)
		if _, _, err := execute(t, args...); err != nil {
			t.Errorf("%v: %v", args, err)
		}
		if _, err := os.Stat(out); err != nil {
			t.Errorf("%v: no output", args)
		}
	}
}

func TestErrors(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out.png")
	tests := []struct {
		args []string
		want string
	}{
		{[]string{refPNG, out, "-s", "10x10", "-w", "5"}, "use either --size or --width/--height"},
		{[]string{refPNG, out, "-w", "-5"}, "width must not be negative"},
		{[]string{refPNG, out, "-s", "abc"}, "invalid size format"},
		{[]string{refPNG, out, "-s", "0x10"}, "invalid width in size"},
		{[]string{refPNG, out, "-s", "x"}, "invalid size format"},
		{[]string{refPNG, out, "-m", "zoom"}, "invalid resize mode"},
		{[]string{refPNG, out, "-q", "0"}, "quality must be between 1 and 100"},
		{[]string{refPNG, out, "-p", "#12"}, "invalid pad color"},
		{[]string{refPNG}, "output file is required"},
		{[]string{"-o", out}, "input file is required"},
		{[]string{"a", "b", "c"}, "several inputs need an output folder"},
		{[]string{"missing.png", out}, "failed to open file"},
		{[]string{refPNG, filepath.Join(t.TempDir(), "out.jp2")}, "writing JPEG 2000 images is not supported"},
		{[]string{refPNG, out, "--bogus"}, "unknown flag: --bogus\nRun 'pixr --help' for usage"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			stdout, stderr, err := execute(t, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
			// Errors are printed once, by main, without the usage dump.
			if strings.Contains(stdout+stderr, "Usage:") || strings.Contains(stdout+stderr, "Error:") {
				t.Errorf("command printed %q / %q", stdout, stderr)
			}
		})
	}
}

func TestWarnings(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		args []string
		want string
	}{
		{[]string{refPNG, filepath.Join(dir, "a.png"), "-q", "50"}, "Warning: --quality has no effect on png output"},
		{[]string{refPNG, filepath.Join(dir, "b.jpg"), "--lossless"}, "Warning: --lossless has no effect on jpeg output"},
		{[]string{filepath.Join("..", "pkg", "image", "testdata", "anim.gif"), filepath.Join(dir, "c.png")}, "only the first frame was written"},
	}
	for _, tt := range tests {
		_, stderr, err := execute(t, tt.args...)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stderr, tt.want) {
			t.Errorf("%v: stderr = %q, want %q", tt.args, stderr, tt.want)
		}
	}
	// Quality on a lossy format, or left at its default, is not a warning.
	_, stderr, _ := execute(t, refPNG, filepath.Join(dir, "d.jpg"), "-q", "50")
	_, stderr2, _ := execute(t, refPNG, filepath.Join(dir, "e.png"))
	if stderr != "" || stderr2 != "" {
		t.Errorf("unexpected warnings %q %q", stderr, stderr2)
	}
}

func TestAnimatedOutputReportsFrames(t *testing.T) {
	out := filepath.Join(t.TempDir(), "anim.webp")
	stdout, _, err := execute(t, filepath.Join("..", "pkg", "image", "testdata", "anim.gif"), out, "-w", "20")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "(20x15 webp, 3 frames)") {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestVersion(t *testing.T) {
	stdout, _, err := execute(t, "--version")
	if err != nil || !strings.Contains(stdout, "pixr version dev") {
		t.Fatalf("stdout %q, err %v", stdout, err)
	}
}

func TestHelpShorthands(t *testing.T) {
	for _, flag := range []string{"-?", "--help", "-h"} {
		stdout, _, err := execute(t, flag)
		if err != nil || !strings.Contains(stdout, "Usage:") {
			t.Errorf("%s: stdout %q, err %v", flag, stdout, err)
		}
	}
}

func TestParsePadColor(t *testing.T) {
	tests := map[string]color.NRGBA{
		"":            {255, 255, 255, 255},
		"#FFFFFF":     {255, 255, 255, 255},
		"ff0000":      {255, 0, 0, 255},
		"#0d1117":     {13, 17, 23, 255},
		"#f00":        {255, 0, 0, 255},
		"#f008":       {255, 0, 0, 136},
		"#11223344":   {0x11, 0x22, 0x33, 0x44},
		"transparent": {},
		"NONE":        {},
		" #ABCDEF ":   {0xab, 0xcd, 0xef, 255},
	}
	for in, want := range tests {
		got, err := parsePadColor(in)
		if err != nil || got != want {
			t.Errorf("parsePadColor(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"#12", "#12345", "#gggggg", "red", "#1234567"} {
		if _, err := parsePadColor(bad); err == nil {
			t.Errorf("parsePadColor(%q) accepted", bad)
		}
	}
}

func TestParseSizeArg(t *testing.T) {
	tests := []struct {
		in           string
		wantW, wantH int
		wantScale    float64
		ok           bool
	}{
		{"", 7, 9, 0, true}, // keeps the separate width and height
		{"512x512", 512, 512, 0, true},
		{" 800 x 600 ", 800, 600, 0, true},
		{"800x", 800, 0, 0, true},
		{"x600", 0, 600, 0, true},
		{"50%", 0, 0, 0.5, true},
		{"12.5 %", 0, 0, 0.125, true},
		{"250%", 0, 0, 2.5, true},
		{"0%", 0, 0, 0, false},
		{"-5%", 0, 0, 0, false},
		{"x%", 0, 0, 0, false},
		{"800", 0, 0, 0, false},
		{"1x2x3", 0, 0, 0, false},
		{"-1x5", 0, 0, 0, false},
		{"axb", 0, 0, 0, false},
	}
	for _, tt := range tests {
		w, h, scale, err := parseSizeArg(tt.in, 7, 9)
		if (err == nil) != tt.ok || (tt.ok && (w != tt.wantW || h != tt.wantH || scale != tt.wantScale)) {
			t.Errorf("parseSizeArg(%q) = %d, %d, %v, %v", tt.in, w, h, scale, err)
		}
	}
}

func TestParseResizeMode(t *testing.T) {
	for in, want := range map[string]pimage.ResizeMode{"fit": "fit", " FILL ": "fill", "Stretch": "stretch"} {
		if got, err := parseResizeMode(in); err != nil || got != want {
			t.Errorf("parseResizeMode(%q) = %q, %v", in, got, err)
		}
	}
}
