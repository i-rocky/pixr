package cmd

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/i-rocky/pixr/pkg/iconset"
	"github.com/i-rocky/pixr/pkg/image"
	"github.com/spf13/cobra"
)

type iconsOptions struct {
	output    string
	platforms string
	name      string
	bg        string
	padding   string
	macShape  string
}

func newIconsCommand() *cobra.Command {
	var o iconsOptions
	cmd := &cobra.Command{
		Use:   "icons <image>",
		Short: "Make app icon sets for iOS, macOS, Android, Windows, Linux and the web",
		Long: `Make every app icon a platform needs from one square image (1024x1024
or larger works best). The input can be a file, an http(s) URL or -.

  ios            ios/AppIcon.appiconset: drop into an Xcode asset catalog
  macos          macos/AppIcon.icns and macos/AppIcon.appiconset
  icon-composer  icon-composer/AppIcon.icon: Xcode 26+ Liquid Glass icon for
                 iOS, iPadOS, macOS and watchOS
  android        android/res: adaptive (with a themed monochrome layer when
                 the image has transparency), round and legacy launcher
                 icons; android/play-store-512.png
  windows        windows/NAME.ico (16 to 256 px)
  linux          linux/hicolor: copy into /usr/share/icons/hicolor
  web            web/: favicon.ico, PNG and maskable icons, apple-touch-icon,
                 site.webmanifest and the <head> tags in head.html

Images with transparency are treated as a logo: platforms that need an opaque
icon put it on --bg with padding. Opaque images are used edge to edge.`,
		Example: `  pixr icons logo.png
  pixr icons logo.png -o build/icons --bg '#1e1e2e' --name myapp
  pixr icons art.png --platform ios,android --padding 0`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runIcons(cmd, o, args[0])
		},
	}
	setupCommand(cmd)
	f := cmd.Flags()
	f.StringVarP(&o.output, "output", "o", "icons", "Output folder")
	f.StringVar(&o.platforms, "platform", "all", "Platforms: ios, macos, icon-composer, android, windows, linux, web or all (comma-separated)")
	f.StringVarP(&o.name, "name", "n", "", "Icon file name for Linux, Windows and the web manifest (default: the input's name)")
	f.StringVar(&o.bg, "bg", "", "Background for icons that must be opaque (default: white)")
	f.StringVar(&o.padding, "padding", "auto", "Margin on each side, in percent of the icon (0-40), or auto (10% for images with transparency)")
	f.StringVar(&o.macShape, "macos-shape", "auto", "macOS icon shape: auto, squircle or none")
	return cmd
}

func runIcons(cmd *cobra.Command, o iconsOptions, input string) error {
	platforms, err := iconset.ParsePlatforms(o.platforms)
	if err != nil {
		return err
	}
	opts := iconset.Options{Platforms: platforms, Padding: -1, MacOSShape: iconset.Shape(strings.ToLower(o.macShape))}
	if o.bg != "" {
		c, err := parseColor(o.bg, "background color")
		if err != nil {
			return err
		}
		opts.Background = &c
	}
	if p := strings.TrimSuffix(strings.TrimSpace(o.padding), "%"); p != "auto" && p != "" {
		v, err := strconv.ParseFloat(p, 64)
		if err != nil || v < 0 || v > 40 {
			return fmt.Errorf("invalid padding: %s (expected a percentage from 0 to 40, or auto)", o.padding)
		}
		opts.Padding = v / 100
	}
	opts.Name = o.name
	if opts.Name == "" {
		base := filepath.Base(image.SourceName(input))
		if input == image.Stdio {
			base = "app"
		}
		opts.Name = strings.TrimSuffix(base, filepath.Ext(base))
	}

	pic, err := image.Load(input, cmd.InOrStdin())
	if err != nil {
		return fmt.Errorf("failed to open image: %w", err)
	}
	if pic.Animated() {
		warn(cmd.ErrOrStderr(), "the input is animated; icons use its first frame")
	}
	rep, err := iconset.Generate(pic.Frames[0], o.output, opts)
	if err != nil {
		return err
	}
	for _, w := range rep.Warnings {
		warn(cmd.ErrOrStderr(), w)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Wrote %d files to %s\n", rep.Files, o.output)
	for _, p := range rep.Sorted() {
		for i, path := range rep.Outputs[p] {
			label := string(p)
			if i > 0 {
				label = ""
			}
			fmt.Fprintf(out, "  %-14s %s\n", label, filepath.Join(o.output, filepath.FromSlash(path)))
		}
	}
	return nil
}
