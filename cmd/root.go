package cmd

import (
	"fmt"
	"image/color"
	"io"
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
	mode          string
	quality       int
	lossless      bool
	format        string
	padColor      string
}

// NewRootCommand builds the pixr command. Each call returns an independent
// command, which keeps tests isolated from one another.
func NewRootCommand() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:     "pixr [input] [output]",
		Short:   "Pixr is an image manipulation tool",
		Version: version,
		Long: `Pixr is a cross-platform CLI tool for image manipulation.
It resizes (fit, fill, stretch), pads and converts images between formats.

Without a size, the image keeps its original dimensions and is only converted.
With only a width or only a height, the other side follows the aspect ratio.`,
		Example: `  pixr input.heic output.jpg                       # convert, keep size
  pixr input.jpg output.png -w 800                 # 800 wide, height keeps aspect
  pixr input.jpg output.webp -s 1920x1080          # fit in 1920x1080, pad with white
  pixr input.png output.png -s 512x512 -p transparent
  pixr input.jpg thumb.jpg -s 300x300 -m fill -q 90
  pixr anim.gif anim.webp -w 320                   # animations keep every frame
  pixr -i input.jpg -o output.png -w 800 -H 600`,
		Args:          cobra.MaximumNArgs(2),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return run(cmd, o, args)
		},
	}

	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return fmt.Errorf("%w\nRun 'pixr --help' for usage", err)
	})

	// Register the help flag with the "?" shorthand before cobra adds its default
	cmd.Flags().BoolP("help", "?", false, "Help for pixr")
	f := cmd.Flags()
	f.StringVarP(&o.input, "input", "i", "", "Input image file")
	f.StringVarP(&o.output, "output", "o", "", "Output image file")
	f.IntVarP(&o.width, "width", "w", 0, "Target width (default: from the source)")
	f.IntVarP(&o.height, "height", "H", 0, "Target height (default: from the source)")
	f.StringVarP(&o.size, "size", "s", "", "Target size as WIDTHxHEIGHT, WIDTHx or xHEIGHT (e.g. 512x512)")
	f.StringVarP(&o.mode, "mode", "m", "fit", "Resize mode when both sides are set: fit, fill or stretch")
	f.IntVarP(&o.quality, "quality", "q", 85, "Quality for JPEG, WebP, AVIF and JPEG XL (1-100)")
	f.BoolVar(&o.lossless, "lossless", false, "Lossless WebP, AVIF or JPEG XL")
	f.StringVarP(&o.format, "format", "f", "", "Output format (default: from the output file extension)")
	f.StringVarP(&o.padColor, "pad-color", "p", "#FFFFFF",
		"Padding and background color: #RGB, #RRGGBB, #RRGGBBAA or transparent")
	return cmd
}

func run(cmd *cobra.Command, o options, args []string) error {
	input, output, err := resolveInputOutput(args, o.input, o.output)
	if err != nil {
		return err
	}

	flags := cmd.Flags()
	if o.size != "" && (flags.Changed("width") || flags.Changed("height")) {
		return fmt.Errorf("use either --size or --width/--height, not both")
	}
	width, height, err := parseSizeArg(o.size, o.width, o.height)
	if err != nil {
		return err
	}
	if err := validateDimension("width", width); err != nil {
		return err
	}
	if err := validateDimension("height", height); err != nil {
		return err
	}
	if err := validateQuality(o.quality); err != nil {
		return err
	}
	mode, err := parseResizeMode(o.mode)
	if err != nil {
		return err
	}
	pad, err := parsePadColor(o.padColor)
	if err != nil {
		return err
	}

	res, err := image.Process(input, output, image.ProcessOptions{
		Width:        width,
		Height:       height,
		ResizeMode:   mode,
		Quality:      o.quality,
		Lossless:     o.lossless,
		OutputFormat: o.format,
		PadColor:     pad,
	})
	if err != nil {
		return err
	}

	stderr := cmd.ErrOrStderr()
	if flags.Changed("quality") && !image.UsesQuality(res.Format) {
		warn(stderr, fmt.Sprintf("--quality has no effect on %s output", res.Format))
	}
	if o.lossless && !image.SupportsLossless(res.Format) {
		warn(stderr, fmt.Sprintf("--lossless has no effect on %s output", res.Format))
	}
	for _, w := range res.Warnings {
		warn(stderr, w)
	}
	frames := ""
	if res.Frames > 1 {
		frames = fmt.Sprintf(", %d frames", res.Frames)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Wrote %s (%dx%d %s%s)\n", output, res.Width, res.Height, res.Format, frames)
	return nil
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
		input = args[0]
		output = args[1]
	default:
		return "", "", fmt.Errorf("too many arguments: expected at most 2 arguments (input and output files)")
	}

	if input == "" {
		return "", "", fmt.Errorf("input file is required")
	}
	if output == "" {
		return "", "", fmt.Errorf("output file is required")
	}
	return input, output, nil
}

// parseSizeArg parses WIDTHxHEIGHT, WIDTHx or xHEIGHT; an empty value keeps
// the width and height given separately.
func parseSizeArg(sizeArg string, currentWidth, currentHeight int) (int, int, error) {
	normalized := strings.TrimSpace(strings.ToLower(sizeArg))
	if normalized == "" {
		return currentWidth, currentHeight, nil
	}

	wStr, hStr, ok := strings.Cut(normalized, "x")
	wStr, hStr = strings.TrimSpace(wStr), strings.TrimSpace(hStr)
	if !ok || strings.Contains(hStr, "x") || (wStr == "" && hStr == "") {
		return 0, 0, fmt.Errorf("invalid size format: %s (expected WIDTHxHEIGHT, WIDTHx or xHEIGHT)", sizeArg)
	}

	var w, h int
	var err error
	if wStr != "" {
		if w, err = strconv.Atoi(wStr); err != nil || w <= 0 {
			return 0, 0, fmt.Errorf("invalid width in size: %s", wStr)
		}
	}
	if hStr != "" {
		if h, err = strconv.Atoi(hStr); err != nil || h <= 0 {
			return 0, 0, fmt.Errorf("invalid height in size: %s", hStr)
		}
	}
	return w, h, nil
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

// parsePadColor accepts #RGB, #RGBA, #RRGGBB, #RRGGBBAA (the # is optional)
// and the names "transparent" and "none".
func parsePadColor(arg string) (color.NRGBA, error) {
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
	invalid := fmt.Errorf("invalid pad color: %s (expected #RGB, #RRGGBB, #RRGGBBAA or transparent)", arg)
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
