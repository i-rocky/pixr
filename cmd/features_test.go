package cmd

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/disintegration/imaging"
	pimage "github.com/i-rocky/pixr/pkg/image"
)

var testdata = filepath.Join("..", "pkg", "image", "testdata")

func td(name string) string { return filepath.Join(testdata, name) }

// executeIn runs pixr with stdin.
func executeIn(t *testing.T, stdin []byte, args ...string) (string, string, error) {
	t.Helper()
	cmd := NewRootCommand()
	var stdout, stderr bytes.Buffer
	cmd.SetIn(bytes.NewReader(stdin))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), stderr.String(), err
}

func TestNewSizeFlags(t *testing.T) {
	tests := []struct {
		args         []string
		wantW, wantH int
	}{
		{[]string{"-s", "50%"}, 48, 32},
		{[]string{"-s", "200%"}, 192, 128},
		{[]string{"--max", "48"}, 48, 32},
		{[]string{"--max", "500", "--no-upscale"}, 96, 64},
		{[]string{"-w", "1000", "--no-upscale"}, 96, 64},
		{[]string{"-s", "300x300", "--no-upscale"}, 96, 64},
		{[]string{"-s", "48x", "--no-upscale"}, 48, 32},
		{[]string{"-s", "64x64", "-m", "fill", "--anchor", "left"}, 64, 64},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out.png")
			_, stderr, err := execute(t, append([]string{refPNG, out}, tt.args...)...)
			if err != nil {
				t.Fatalf("error: %v (stderr %q)", err, stderr)
			}
			if w, h := outputSize(t, out); w != tt.wantW || h != tt.wantH {
				t.Errorf("output %dx%d, want %dx%d", w, h, tt.wantW, tt.wantH)
			}
		})
	}
}

func TestNewFlagErrors(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out.jpg")
	tests := []struct {
		args []string
		want string
	}{
		{[]string{refPNG, out, "--max", "10", "-s", "5x5"}, "either --max"},
		{[]string{refPNG, out, "--max", "10", "-w", "5"}, "either --max"},
		{[]string{refPNG, out, "--max", "-3"}, "--max must be"},
		{[]string{refPNG, out, "--anchor", "middle"}, "invalid anchor"},
		{[]string{refPNG, out, "--target-size", "abc"}, "invalid file size"},
		{[]string{refPNG, out, "--target-size", "0KB"}, "invalid file size"},
		{[]string{refPNG, out, "--target-size", "10KB", "--lossless"}, "--lossless"},
		{[]string{refPNG, out, "--target-size", "10KB", "-q", "50"}, "drop --quality"},
		{[]string{refPNG, filepath.Join(t.TempDir(), "o.png"), "--target-size", "10KB"}, "lossy output format"},
		{[]string{refPNG, out, "-s", "0%"}, "invalid percentage"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args[2:], " "), func(t *testing.T) {
			_, _, err := execute(t, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestTargetSizeFlag(t *testing.T) {
	big := filepath.Join(t.TempDir(), "big.png")
	img, _ := pimage.OpenImage(refPNG)
	if err := imaging.Save(imaging.Resize(img, 480, 320, imaging.Lanczos), big); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out.jpg")
	stdout, _, err := execute(t, big, out, "--target-size", "6KB")
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(out)
	if st.Size() > 6000 || !strings.Contains(stdout, "quality ") || !strings.Contains(stdout, " KB)") {
		t.Errorf("size %d, stdout %q", st.Size(), stdout)
	}
}

func TestParseBytes(t *testing.T) {
	for in, want := range map[string]int64{
		"300KB": 300000, "300kb": 300000, "300 KB": 300000, "1.5MB": 1500000, "2m": 2000000,
		"1KiB": 1024, "1.5MiB": 1572864, "1GB": 1e9, "50000": 50000, "50000B": 50000, "200k": 200000,
	} {
		if got, err := parseBytes(in); err != nil || got != want {
			t.Errorf("parseBytes(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "KB", "-1KB", "abc", "0", "0.0001B", "1TB"} {
		if _, err := parseBytes(bad); err == nil {
			t.Errorf("parseBytes(%q) accepted", bad)
		}
	}
}

func TestStdinStdoutCLI(t *testing.T) {
	png, _ := os.ReadFile(refPNG)
	stdout, stderr, err := executeIn(t, png, "-", "-", "-f", "jpg", "-w", "48")
	if err != nil {
		t.Fatal(err)
	}
	pic, err := pimage.Decode([]byte(stdout), pimage.FormatJPEG)
	if err != nil || pic.Bounds().Dx() != 48 {
		t.Fatalf("stdout is not the image: %v", err)
	}
	if !strings.Contains(stderr, "Wrote standard output (48x32 jpeg)") {
		t.Errorf("the status line belongs on stderr when the image is on stdout: %q", stderr)
	}

	out := filepath.Join(t.TempDir(), "o.webp")
	if _, _, err := executeIn(t, png, "-i", "-", "-o", out); err != nil {
		t.Fatal(err)
	}
	if w, _ := outputSize(t, out); w != 96 {
		t.Errorf("stdin to file: width %d", w)
	}
}

func TestURLInputCLI(t *testing.T) {
	png, _ := os.ReadFile(refPNG)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pics/photo.png" {
			w.Write(png)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	dir := t.TempDir()
	out := filepath.Join(dir, "o.png")
	if _, _, err := execute(t, srv.URL+"/pics/photo.png", out, "-w", "48"); err != nil {
		t.Fatal(err)
	}
	if w, _ := outputSize(t, out); w != 48 {
		t.Errorf("width %d", w)
	}
	// In a batch, the URL's file name names the output.
	if _, _, err := execute(t, srv.URL+"/pics/photo.png", "-o", dir+"/", "-f", "webp"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "photo.webp")); err != nil {
		t.Error(err)
	}
	if _, _, err := execute(t, srv.URL+"/nope.png", out); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("missing URL: %v", err)
	}
}

// batchDir copies some fixtures into a fresh folder.
func batchDir(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		data, err := os.ReadFile(td(n))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, n), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestBatch(t *testing.T) {
	in := batchDir(t, "ref.png", "anim.gif", "rot6.jpg")
	outDir := filepath.Join(t.TempDir(), "out") + "/"
	names := []string{"ref.png", "anim.gif", "rot6.jpg"}
	var args []string
	for _, n := range names {
		args = append(args, filepath.Join(in, n))
	}
	stdout, stderr, err := execute(t, append(args, "-o", outDir, "-f", "webp", "-s", "50%", "-j", "3")...)
	if err != nil {
		t.Fatalf("%v (stderr %q)", err, stderr)
	}
	want := []string{
		"Wrote " + filepath.Join(outDir, "ref.webp") + " (48x32 webp)",
		"Wrote " + filepath.Join(outDir, "anim.webp") + " (20x15 webp, 3 frames)",
		"Wrote " + filepath.Join(outDir, "rot6.webp") + " (48x32 webp)",
	}
	if got := strings.Split(strings.TrimSpace(stdout), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("stdout (must follow input order):\n%s\nwant:\n%s", stdout, strings.Join(want, "\n"))
	}
	for _, n := range []string{"ref.webp", "anim.webp", "rot6.webp"} {
		if f := sniff(t, filepath.Join(outDir, n)); f != pimage.FormatWebP {
			t.Errorf("%s is %s", n, f)
		}
	}
}

func sniff(t *testing.T, path string) pimage.Format {
	t.Helper()
	info, err := pimage.Inspect(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	return info.Format
}

func TestBatchForms(t *testing.T) {
	in := batchDir(t, "ref.png", "ref.jpg", "anim.gif")
	sub := filepath.Join(in, "sub")
	os.Mkdir(sub, 0o755)
	os.WriteFile(filepath.Join(sub, "notes.txt"), []byte("hi"), 0o644)

	check := func(t *testing.T, dir string, want ...string) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range entries {
			got = append(got, e.Name())
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s holds %v, want %v", dir, got, want)
		}
	}

	t.Run("folder input keeps formats", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "o")
		if _, stderr, err := execute(t, in, "-o", out, "-w", "20"); err != nil {
			t.Fatalf("%v %s", err, stderr)
		}
		check(t, out, "anim.gif", "ref.jpg", "ref.png")
		if w, _ := outputSize(t, filepath.Join(out, "ref.jpg")); w != 20 {
			t.Errorf("width %d", w)
		}
	})
	t.Run("unexpanded glob", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "o")
		if _, _, err := execute(t, filepath.Join(in, "*.png"), filepath.Join(in, "*.gif"), "-o", out, "-f", "webp"); err != nil {
			t.Fatal(err)
		}
		check(t, out, "anim.webp", "ref.webp")
	})
	t.Run("existing folder as last argument", func(t *testing.T) {
		out := t.TempDir()
		if _, _, err := execute(t, filepath.Join(in, "ref.png"), filepath.Join(in, "anim.gif"), out); err != nil {
			t.Fatal(err)
		}
		check(t, out, "anim.gif", "ref.png")
	})
	t.Run("single input into folder", func(t *testing.T) {
		out := t.TempDir()
		if _, _, err := execute(t, filepath.Join(in, "ref.png"), out); err != nil {
			t.Fatal(err)
		}
		check(t, out, "ref.png")
	})
	t.Run("errors", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "file.png")
		os.WriteFile(file, []byte("x"), 0o644)
		tests := []struct {
			args []string
			want string
		}{
			{[]string{filepath.Join(in, "ref.png"), filepath.Join(in, "ref.jpg"), "-o", filepath.Join(t.TempDir(), "x.png")}, "looks like a file name"},
			{[]string{in, "-o", file}, "is a file"},
			{[]string{filepath.Join(in, "ref.png"), filepath.Join(in, "ref.jpg"), "-o", t.TempDir(), "-f", "png"}, "would both be written"},
			{[]string{filepath.Join(in, "*.nothing"), "-o", t.TempDir()}, "no files match"},
			{[]string{sub, "-o", t.TempDir()}, "no images found"},
			{[]string{"-", filepath.Join(in, "ref.png"), "-o", t.TempDir()}, "standard input"},
			{[]string{filepath.Join(in, "ref.png"), filepath.Join(in, "ref.jpg"), filepath.Join(in, "anim.gif")}, "output folder"},
		}
		for _, tt := range tests {
			_, _, err := execute(t, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("%v: error = %v, want %q", tt.args, err, tt.want)
			}
		}
	})
	t.Run("one failure does not stop the rest", func(t *testing.T) {
		bad := filepath.Join(in, "broken.png")
		os.WriteFile(bad, []byte("not a png"), 0o644)
		defer os.Remove(bad)
		out := t.TempDir()
		stdout, stderr, err := execute(t, filepath.Join(in, "ref.png"), bad, filepath.Join(in, "ref.jpg"), "-o", out)
		if err == nil || !strings.Contains(err.Error(), "1 of 3 images failed") {
			t.Errorf("error = %v", err)
		}
		if !strings.Contains(stderr, "broken.png") || strings.Count(stdout, "Wrote") != 2 {
			t.Errorf("stdout %q stderr %q", stdout, stderr)
		}
		check(t, out, "ref.jpg", "ref.png")
	})
}

func TestInfoCommand(t *testing.T) {
	stdout, _, err := execute(t, "info", td("anim.gif"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Format:         GIF", "Size:           40x30", "Animation:      3 frames, 0.90s, loops forever", "Transparency:   yes", "Color profile:  none"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("info output lacks %q:\n%s", want, stdout)
		}
	}
	stdout, _, err = execute(t, "info", td("icc.jpg"), "--json")
	if err != nil {
		t.Fatal(err)
	}
	var one pimage.Info
	if err := json.Unmarshal([]byte(stdout), &one); err != nil || one.Width != 96 || one.ColorProfile == "" {
		t.Errorf("--json for one image: %v %s", err, stdout)
	}
	stdout, _, err = execute(t, "info", td("ref.png"), td("ref.webp"), "--json")
	var many []pimage.Info
	if err != nil || json.Unmarshal([]byte(stdout), &many) != nil || len(many) != 2 || many[1].Format != pimage.FormatWebP {
		t.Errorf("--json for two images: %v %s", err, stdout)
	}
	png, _ := os.ReadFile(refPNG)
	if stdout, _, err := executeIn(t, png, "info", "-"); err != nil || !strings.Contains(stdout, "standard input") {
		t.Errorf("info from stdin: %v %q", err, stdout)
	}
	if _, _, err := execute(t, "info", td("missing.png")); err == nil {
		t.Errorf("missing file accepted")
	}
	_, stderr, err := execute(t, "info", td("ref.png"), td("missing.png"))
	if err == nil || !strings.Contains(err.Error(), "1 of 2") || !strings.Contains(stderr, "missing.png") {
		t.Errorf("partial failure: %v %q", err, stderr)
	}
	if _, _, err := execute(t, "info"); err == nil {
		t.Errorf("info without arguments accepted")
	}
}

func TestIconsCommand(t *testing.T) {
	src := filepath.Join(t.TempDir(), "My Logo.png")
	logo := imaging.New(1024, 1024, color.NRGBA{})
	logo = imaging.Overlay(logo, imaging.New(600, 600, color.NRGBA{200, 0, 0, 255}), image.Pt(212, 212), 1)
	if err := imaging.Save(logo, src); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "icons")
	stdout, stderr, err := execute(t, "icons", src, "-o", out, "--bg", "#123456", "--platform", "windows,linux,web")
	if err != nil {
		t.Fatalf("%v %s", err, stderr)
	}
	if stderr != "" {
		t.Errorf("stderr %q", stderr)
	}
	for _, want := range []string{"Wrote 17 files to " + out, "windows", "my-logo.ico", "linux", "web"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "linux/hicolor/48x48/apps/my-logo.png")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(out, "ios")); !os.IsNotExist(err) {
		t.Errorf("ios generated without being asked")
	}

	// Without --bg, a transparent logo warns about the white background.
	_, stderr, err = execute(t, "icons", src, "-o", t.TempDir(), "--platform", "ios", "-n", "x")
	if err != nil || !strings.Contains(stderr, "--bg") {
		t.Errorf("err %v stderr %q", err, stderr)
	}

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"icons", src, "--platform", "tvos"}, "unknown platform"},
		{[]string{"icons", src, "--padding", "60"}, "invalid padding"},
		{[]string{"icons", src, "--padding", "x"}, "invalid padding"},
		{[]string{"icons", src, "--bg", "blue"}, "invalid background color"},
		{[]string{"icons", src, "--macos-shape", "circle"}, "unknown macOS shape"},
		{[]string{"icons", td("missing.png")}, "failed to open image"},
		{[]string{"icons"}, "accepts 1 arg"},
	} {
		_, _, err := execute(t, append(tt.args, "-o", t.TempDir())...)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%v: error = %v, want %q", tt.args, err, tt.want)
		}
	}
}

func TestSubcommandHelp(t *testing.T) {
	for _, args := range [][]string{{"icons", "-?"}, {"info", "--help"}} {
		stdout, _, err := execute(t, args...)
		if err != nil || !strings.Contains(stdout, "Usage:") {
			t.Errorf("%v: %v %q", args, err, stdout)
		}
	}
	stdout, _, _ := execute(t, "--help")
	for _, want := range []string{"icons", "info", "--max", "--no-upscale", "--anchor", "--target-size", "--jobs"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}
