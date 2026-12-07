package cmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/i-rocky/pixr/pkg/image"
	"github.com/spf13/cobra"
)

func newInfoCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "info <image>...",
		Short: "Describe images: format, size, frames, transparency, color profile",
		Long: `Describe images as pixr reads them: format, size (after EXIF/HEIF
orientation), animation frames, transparency and the embedded color profile.
An image can be a file, an http(s) URL or - for standard input.`,
		Example: `  pixr info photo.heic
  pixr info *.png --json`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			files, err := expandInfoInputs(args)
			if err != nil {
				return err
			}
			var infos []*image.Info
			failed := 0
			for _, name := range files {
				info, err := image.Inspect(name, cmd.InOrStdin())
				if err != nil {
					if len(files) == 1 {
						return err
					}
					failed++
					fmt.Fprintf(cmd.ErrOrStderr(), "Error: %s: %v\n", name, err)
					continue
				}
				infos = append(infos, info)
			}
			out := cmd.OutOrStdout()
			if asJSON {
				var v any = infos
				if len(files) == 1 {
					v = infos[0]
				}
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				if err := enc.Encode(v); err != nil {
					return err
				}
			} else {
				for i, info := range infos {
					if i > 0 {
						fmt.Fprintln(out)
					}
					fmt.Fprint(out, formatInfo(info))
				}
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d images could not be read", failed, len(files))
			}
			return nil
		},
	}
	setupCommand(cmd)
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON (an object for one image, an array for several)")
	return cmd
}

func expandInfoInputs(args []string) ([]string, error) {
	if len(args) == 1 && args[0] == image.Stdio {
		return args, nil
	}
	return expandInputs(args)
}

func formatInfo(i *image.Info) string {
	var b strings.Builder
	row := func(k, v string) { fmt.Fprintf(&b, "  %-15s %s\n", k+":", v) }
	name := i.Source
	if name == image.Stdio {
		name = "standard input"
	}
	fmt.Fprintf(&b, "%s\n", name)
	row("Format", image.FormatName(i.Format))
	row("Size", fmt.Sprintf("%dx%d", i.Width, i.Height))
	if i.Frames > 1 {
		loops := "forever"
		if i.Loops > 0 {
			loops = fmt.Sprintf("%d times", i.Loops)
		}
		row("Animation", fmt.Sprintf("%d frames, %.2fs, loops %s", i.Frames, float64(i.DurationMS)/1000, loops))
	}
	row("Transparency", yesNo(i.Transparent))
	profile := "none"
	if i.ICCBytes > 0 {
		profile = fmt.Sprintf("%s (%s)", i.ColorProfile, image.FormatBytes(int64(i.ICCBytes)))
	}
	row("Color profile", profile)
	row("File size", image.FormatBytes(int64(i.Bytes)))
	return b.String()
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}
