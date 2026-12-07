package cmd

import (
	"fmt"
	"image/color"
	"io"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/i-rocky/pixr/pkg/image"
	"github.com/spf13/cobra"
)

// Overridden at release time via -ldflags "-X github.com/i-rocky/pixr/cmd.version=vX.Y.Z".
var version = "dev"

type options struct {
	input, output string
	width, height int
	size          string
	maxSide       int
	noUpscale     bool
	mode          string
	anchor        string
	quality       int
	targetSize    string
	lossless      bool
	format        string
	padColor      string
	jobs          int
}

// NewRootCommand builds the pixr command. Each call returns an independent
// command, which keeps tests isolated from one another.
func NewRootCommand() *cobra.Command {
	image.UserAgent = "pixr/" + version
	var o options
	cmd := &cobra.Command{
		Use:     "pixr [input...] [output]",
		Short:   "Pixr is an image manipulation tool",
		Version: version,
		Long: `Pixr is a cross-platform CLI tool for image manipulation.
It resizes (fit, fill, stretch), pads and converts images between formats,
and makes app icon sets (pixr icons) and describes images (pixr info).

Without a size, the image keeps its original dimensions and is only converted.
With only a width or only a height, the other side follows the aspect ratio.

An input can be a file, an http(s) URL, or - for standard input; the output
can be - for standard output. Several inputs (files, folders or globs) need
an output folder: -o DIR/.`,
		Example: `  pixr input.heic output.jpg                       # convert, keep size
  pixr input.jpg output.png -w 800                 # 800 wide, height keeps aspect
  pixr input.jpg output.webp -s 1920x1080          # fit in 1920x1080, pad with white
  pixr input.jpg half.jpg -s 50%                   # half size
  pixr photo.jpg web.jpg --max 2048 --no-upscale   # longest side at most 2048
  pixr input.jpg thumb.jpg -s 300x300 -m fill --anchor top
  pixr input.png upload.jpg --target-size 300KB    # best quality under 300 KB
  pixr *.heic -o out/ -f jpg -s 1920x              # batch into a folder
  pixr https://example.com/a.png a.webp            # read from a URL
  cat a.png | pixr - -f webp - > a.webp            # standard input/output
  pixr anim.gif anim.webp -w 320                   # animations keep every frame`,
		Args:          cobra.ArbitraryArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return run(cmd, o, args)
		},
	}
	setupCommand(cmd)

	f := cmd.Flags()
	f.StringVarP(&o.input, "input", "i", "", "Input image file, URL or - for standard input")
	f.StringVarP(&o.output, "output", "o", "", "Output image file, - for standard output, or a folder (DIR/) for several inputs")
	f.IntVarP(&o.width, "width", "w", 0, "Target width (default: from the source)")
	f.IntVarP(&o.height, "height", "H", 0, "Target height (default: from the source)")
	f.StringVarP(&o.size, "size", "s", "", "Target size as WIDTHxHEIGHT, WIDTHx, xHEIGHT or a percentage (e.g. 512x512, 50%)")
	f.IntVar(&o.maxSide, "max", 0, "Longest side in pixels, keeping the aspect ratio")
	f.BoolVar(&o.noUpscale, "no-upscale", false, "Never enlarge: images that already fit keep their size")
	f.StringVarP(&o.mode, "mode", "m", "fit", "Resize mode when both sides are set: fit, fill or stretch")
	f.StringVar(&o.anchor, "anchor", "center", "Part kept by fill, and image position in fit padding: center, top, bottom, left, right, top-left, ...")
	f.IntVarP(&o.quality, "quality", "q", 85, "Quality for JPEG, WebP, AVIF and JPEG XL (1-100)")
	f.StringVar(&o.targetSize, "target-size", "", "Pick the best quality that fits this file size (e.g. 300KB, 1.5MB); lossy formats only")
	f.BoolVar(&o.lossless, "lossless", false, "Lossless WebP, AVIF or JPEG XL")
	f.StringVarP(&o.format, "format", "f", "", "Output format (default: from the output file extension)")
	f.StringVarP(&o.padColor, "pad-color", "p", "#FFFFFF",
		"Padding and background color: #RGB, #RRGGBB, #RRGGBBAA or transparent")
	f.IntVarP(&o.jobs, "jobs", "j", 0, "Images processed at once with several inputs (default: number of CPUs)")

	cmd.AddCommand(newInfoCommand(), newIconsCommand())
	return cmd
}

// setupCommand applies the settings every pixr command shares.
func setupCommand(cmd *cobra.Command) {
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return fmt.Errorf("%w\nRun '%s --help' for usage", err, c.CommandPath())
	})
	// Register the help flag with the "?" shorthand before cobra adds its default
	cmd.Flags().BoolP("help", "?", false, "Help for "+cmd.Name())
}

func run(cmd *cobra.Command, o options, args []string) error {
	popts, err := processOptions(cmd, o)
	if err != nil {
		return err
	}
	popts.Stdin = cmd.InOrStdin()
	popts.Stdout = cmd.OutOrStdout()

	if isBatch(args, o) {
		return runBatch(cmd, o, args, popts)
	}
	input, output, err := resolveInputOutput(args, o.input, o.output)
	if err != nil {
		return err
	}
	if output != image.Stdio && isDirTarget(output) {
		o.input, o.output = "", output
		return runBatch(cmd, o, []string{input}, popts)
	}
	res, err := image.Process(input, output, popts)
	if err != nil {
		return err
	}
	// Keep standard output clean when the image itself goes there.
	msgOut := cmd.OutOrStdout()
	if output == image.Stdio {
		msgOut = cmd.ErrOrStderr()
	}
	report(cmd, msgOut, output, res, popts)
	return nil
}

func processOptions(cmd *cobra.Command, o options) (image.ProcessOptions, error) {
	var p image.ProcessOptions
	flags := cmd.Flags()
	if o.size != "" && (flags.Changed("width") || flags.Changed("height")) {
		return p, fmt.Errorf("use either --size or --width/--height, not both")
	}
	if o.maxSide != 0 && (o.size != "" || flags.Changed("width") || flags.Changed("height")) {
		return p, fmt.Errorf("use either --max or --size/--width/--height, not both")
	}
	width, height, scale, err := parseSizeArg(o.size, o.width, o.height)
	if err != nil {
		return p, err
	}
	if err := validateDimension("width", width); err != nil {
		return p, err
	}
	if err := validateDimension("height", height); err != nil {
		return p, err
	}
	if o.maxSide < 0 {
		return p, fmt.Errorf("--max must be a positive number of pixels")
	}
	if err := validateQuality(o.quality); err != nil {
		return p, err
	}
	mode, err := parseResizeMode(o.mode)
	if err != nil {
		return p, err
	}
	anchor, err := image.ParseAnchor(o.anchor)
	if err != nil {
		return p, err
	}
	pad, err := parseColor(o.padColor, "pad color")
	if err != nil {
		return p, err
	}
	var target int64
	if o.targetSize != "" {
		if target, err = parseBytes(o.targetSize); err != nil {
			return p, err
		}
		if o.lossless {
			return p, fmt.Errorf("--target-size cannot be combined with --lossless")
		}
		if flags.Changed("quality") {
			return p, fmt.Errorf("--target-size picks the quality itself; drop --quality")
		}
	}
	return image.ProcessOptions{
		Width:        width,
		Height:       height,
		Scale:        scale,
		MaxSide:      o.maxSide,
		NoUpscale:    o.noUpscale,
		ResizeMode:   mode,
		Anchor:       anchor,
		Quality:      o.quality,
		TargetBytes:  target,
		Lossless:     o.lossless,
		OutputFormat: o.format,
		PadColor:     pad,
	}, nil
}

// report prints the result line and any warnings for one written image.
func report(cmd *cobra.Command, w io.Writer, output string, res *image.Result, p image.ProcessOptions) {
	stderr := cmd.ErrOrStderr()
	flags := cmd.Flags()
	if flags.Changed("quality") && !image.UsesQuality(res.Format) {
		warn(stderr, fmt.Sprintf("--quality has no effect on %s output", res.Format))
	}
	if p.Lossless && !image.SupportsLossless(res.Format) {
		warn(stderr, fmt.Sprintf("--lossless has no effect on %s output", res.Format))
	}
	for _, msg := range res.Warnings {
		warn(stderr, msg)
	}
	fmt.Fprintf(w, "Wrote %s (%s)\n", displayOutput(output), describe(res, p))
}

func describe(res *image.Result, p image.ProcessOptions) string {
	s := fmt.Sprintf("%dx%d %s", res.Width, res.Height, res.Format)
	if res.Frames > 1 {
		s += fmt.Sprintf(", %d frames", res.Frames)
	}
	if p.TargetBytes > 0 {
		s += fmt.Sprintf(", quality %d, %s", res.Quality, image.FormatBytes(int64(res.Bytes)))
	}
	return s
}

func displayOutput(output string) string {
	if output == image.Stdio {
		return "standard output"
	}
	return output
}

func warn(w io.Writer, msg string) { fmt.Fprintf(w, "Warning: %s\n", msg) }

func resolveInputOutput(args []string, input, output string) (string, string, error) {
	switch len(args) {
	case 0:
	case 1:
		if input == "" {
			input = args[0]
		} else {
			output = args[0]
		}
	case 2:
		if input != "" || output != "" {
			return "", "", fmt.Errorf("too many arguments: give the input and output either as arguments or with -i/-o")
		}
		input = args[0]
		output = args[1]
	default:
		return "", "", fmt.Errorf("too many arguments: to convert several images, give an output folder with -o DIR/")
	}

	if input == "" {
		return "", "", fmt.Errorf("input file is required")
	}
	if output == "" {
		return "", "", fmt.Errorf("output file is required")
	}
	return input, output, nil
}

// parseSizeArg parses WIDTHxHEIGHT, WIDTHx, xHEIGHT or a percentage such as
// 50%; an empty value keeps the width and height given separately. A
// percentage is returned as a scale factor.
func parseSizeArg(sizeArg string, currentWidth, currentHeight int) (int, int, float64, error) {
	normalized := strings.TrimSpace(strings.ToLower(sizeArg))
	if normalized == "" {
		return currentWidth, currentHeight, 0, nil
	}
	if pct, ok := strings.CutSuffix(normalized, "%"); ok {
		v, err := strconv.ParseFloat(strings.TrimSpace(pct), 64)
		if err != nil || v <= 0 || math.IsInf(v, 0) || math.IsNaN(v) {
			return 0, 0, 0, fmt.Errorf("invalid percentage in size: %s", sizeArg)
		}
		return 0, 0, v / 100, nil
	}

	wStr, hStr, ok := strings.Cut(normalized, "x")
	wStr, hStr = strings.TrimSpace(wStr), strings.TrimSpace(hStr)
	if !ok || strings.Contains(hStr, "x") || (wStr == "" && hStr == "") {
		return 0, 0, 0, fmt.Errorf("invalid size format: %s (expected WIDTHxHEIGHT, WIDTHx, xHEIGHT or a percentage)", sizeArg)
	}

	var w, h int
	var err error
	if wStr != "" {
		if w, err = strconv.Atoi(wStr); err != nil || w <= 0 {
			return 0, 0, 0, fmt.Errorf("invalid width in size: %s", wStr)
		}
	}
	if hStr != "" {
		if h, err = strconv.Atoi(hStr); err != nil || h <= 0 {
			return 0, 0, 0, fmt.Errorf("invalid height in size: %s", hStr)
		}
	}
	return w, h, 0, nil
}

// parseBytes parses a file size such as 300KB, 1.5MB, 200k or 50000. KB, MB
// and GB are decimal (1 KB = 1000 bytes), so the result never exceeds a limit
// stated in either convention; KiB, MiB and GiB are binary.
func parseBytes(s string) (int64, error) {
	t := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
	units := []struct {
		suffix string
		mult   float64
	}{
		{"kib", 1 << 10}, {"mib", 1 << 20}, {"gib", 1 << 30},
		{"kb", 1e3}, {"mb", 1e6}, {"gb", 1e9},
		{"k", 1e3}, {"m", 1e6}, {"g", 1e9}, {"b", 1},
	}
	mult := 1.0
	for _, u := range units {
		if num, ok := strings.CutSuffix(t, u.suffix); ok {
			t, mult = num, u.mult
			break
		}
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil || v <= 0 || math.IsInf(v, 0) || math.IsNaN(v) {
		return 0, fmt.Errorf("invalid file size: %s (expected e.g. 300KB, 1.5MB or 50000)", s)
	}
	n := int64(math.Floor(v * mult))
	if n < 1 {
		return 0, fmt.Errorf("invalid file size: %s (must be at least 1 byte)", s)
	}
	return n, nil
}

func parseResizeMode(modeArg string) (image.ResizeMode, error) {
	switch strings.ToLower(strings.TrimSpace(modeArg)) {
	case "fit":
		return image.ResizeModeFit, nil
	case "fill":
		return image.ResizeModeFill, nil
	case "stretch":
		return image.ResizeModeStretch, nil
	default:
		return "", fmt.Errorf("invalid resize mode: %s (expected fit, fill or stretch)", modeArg)
	}
}

// parsePadColor parses the --pad-color value.
func parsePadColor(arg string) (color.NRGBA, error) { return parseColor(arg, "pad color") }

// parseColor accepts #RGB, #RGBA, #RRGGBB, #RRGGBBAA (the # is optional)
// and the names "transparent" and "none". An empty value is white.
func parseColor(arg, what string) (color.NRGBA, error) {
	s := strings.ToLower(strings.TrimSpace(arg))
	switch s {
	case "":
		return color.NRGBA{R: 255, G: 255, B: 255, A: 255}, nil
	case "transparent", "none":
		return color.NRGBA{}, nil
	}
	hex := strings.TrimPrefix(s, "#")
	if len(hex) == 3 || len(hex) == 4 {
		var expanded strings.Builder
		for _, c := range hex {
			expanded.WriteRune(c)
			expanded.WriteRune(c)
		}
		hex = expanded.String()
	}
	if len(hex) == 6 {
		hex += "ff"
	}
	invalid := fmt.Errorf("invalid %s: %s (expected #RGB, #RRGGBB, #RRGGBBAA or transparent)", what, arg)
	if len(hex) != 8 {
		return color.NRGBA{}, invalid
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return color.NRGBA{}, invalid
	}
	return color.NRGBA{R: uint8(v >> 24), G: uint8(v >> 16), B: uint8(v >> 8), A: uint8(v)}, nil
}

// validateDimension rejects negative sizes; 0 means "derive from the source".
func validateDimension(name string, value int) error {
	if value < 0 {
		return fmt.Errorf("%s must not be negative", name)
	}
	return nil
}

func validateQuality(value int) error {
	if value < 1 || value > 100 {
		return fmt.Errorf("quality must be between 1 and 100")
	}
	return nil
}

// Execute runs the pixr command. This is called by main.main().
func Execute() error {
	return NewRootCommand().Execute()
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}
