# Pixr - Image Manipulation Tool

Pixr is a cross-platform CLI tool for image manipulation written in Go. It resizes (fit, fill, stretch), pads and converts images between formats, makes app icon sets for every platform from one image, and describes images.

## Features

- Convert between JPEG, PNG, GIF, BMP, TIFF, WebP, AVIF, JPEG XL, ICO and ICNS; read HEIC/HEIF
- Resize with three modes (fit, fill, stretch), scaling up or down, or only down with `--no-upscale`
- Keep the original size, give just a width or a height, a percentage, or a longest side
- Choose which part fill mode keeps (`--anchor top`, ...)
- Hit a file size: `--target-size 300KB` picks the best quality that fits
- Convert many images at once into a folder, in parallel
- Read from files, http(s) URLs or standard input; write to files or standard output
- Make app icon sets for iOS, macOS (including Xcode 26 Icon Composer), Android, Windows, Linux and the web
- Describe images with `pixr info`
- Animated GIF, WebP and AVIF keep every frame, with their timing
- Apply EXIF (JPEG, WebP) and HEIF/AVIF rotation so photos come out upright
- Handle transparency: kept where the format supports it, filled with the pad color where it doesn't
- Carry ICC color profiles from JPEG/PNG input to JPEG/PNG output
- Never leaves a partial or empty file behind when something fails
- Self-contained binaries for Linux, macOS and Windows (static on Linux and Windows)

## Installation

### Debian/Ubuntu (apt)

```sh
curl -fsSL https://apt.clapbox.net/rocky-oss.gpg \
  | sudo tee /usr/share/keyrings/rocky-oss.gpg >/dev/null
echo "deb [signed-by=/usr/share/keyrings/rocky-oss.gpg] https://apt.clapbox.net stable main" \
  | sudo tee /etc/apt/sources.list.d/rocky-oss.list
sudo apt update && sudo apt install pixr
```

### From Source

1. Clone the repository:
   ```
   git clone https://github.com/i-rocky/pixr.git
   cd pixr
   ```

2. Build the binary:
   ```
   go build -o pixr
   ```

3. (Optional) Move the binary to a directory in your PATH:
   ```
   # Linux/macOS
   sudo mv pixr /usr/local/bin/

   # Windows
   # Move pixr.exe to a directory in your PATH
   ```

### Go Install

```
go install github.com/i-rocky/pixr@latest
```

HEIC/HEIF support is built with cgo, so `go install` and source builds need a C compiler (for example `gcc` or Xcode's command line tools). Without one (`CGO_ENABLED=0`), pixr builds without HEIC support and everything else works the same. On Windows with MinGW, also set `CGO_CFLAGS` and `CGO_CXXFLAGS` to `-O2 -g -DLIBDE265_STATIC_BUILD`.

## Usage

```
pixr input.heic output.jpg                  # convert; keep the original size
pixr input.jpg output.png -w 800            # 800 wide, height follows the aspect ratio
pixr input.jpg output.png -s 800x600        # fit inside 800x600, pad the rest
pixr input.jpg output.jpg -s 50%            # half size
pixr input.jpg output.jpg --max 2048        # longest side 2048
pixr -i input.jpg -o output.png -w 800 -H 600
```

Input and output can be given as positional arguments or with `-i`/`-o`. With one positional argument, it fills whichever of the two was not given as a flag.

An input can be a file, an `http://` or `https://` URL, or `-` for standard input. The output can be `-` for standard output; without `--format` it keeps the input's format, and the "Wrote ..." line goes to standard error.

### Several images

Give several inputs (files, folders or glob patterns) and an output folder. Each output keeps its input's name, with the extension of `--format` if given:

```
pixr *.heic -o out/ -f jpg -s 1920x         # every HEIC as a 1920-wide JPEG
pixr photos/ -o web/ --max 2048 --no-upscale -f webp
pixr a.png b.png existing-folder            # the last argument may be an existing folder
```

Folders contribute their image files (not subfolders). Patterns are expanded by pixr too, so quoting them works on every shell. Images are processed in parallel (`-j` sets how many at once); results are printed in input order, a failed image is reported and the rest still run, and pixr exits with an error if any failed. Two inputs that would write the same output name are refused before anything is written.

### Options

| Flag | Description | Default |
| --- | --- | --- |
| `-i`, `--input` | Input image file, URL or `-` | |
| `-o`, `--output` | Output image file, `-`, or a folder (`DIR/`) for several inputs | |
| `-w`, `--width` | Target width | from the source |
| `-H`, `--height` | Target height | from the source |
| `-s`, `--size` | Target size as `WIDTHxHEIGHT`, `WIDTHx`, `xHEIGHT` or a percentage like `50%` (can't be combined with `-w`/`-H`) | |
| `--max` | Longest side in pixels, keeping the aspect ratio (can't be combined with `-s`/`-w`/`-H`) | |
| `--no-upscale` | Never enlarge the image | off |
| `-m`, `--mode` | Resize mode when both sides are set: `fit`, `fill` or `stretch` | `fit` |
| `--anchor` | Part kept by `fill`, and where `fit` places the image in its padding: `center`, `top`, `bottom`, `left`, `right`, `top-left`, `top-right`, `bottom-left`, `bottom-right` | `center` |
| `-q`, `--quality` | Quality for JPEG, WebP, AVIF and JPEG XL (1-100) | `85` |
| `--target-size` | Use the highest quality whose file fits this size, e.g. `300KB`, `1.5MB` (JPEG, WebP, AVIF, JPEG XL) | |
| `--lossless` | Lossless WebP, AVIF or JPEG XL | off |
| `-f`, `--format` | Output format, overriding the output file's extension | from the extension |
| `-p`, `--pad-color` | Padding and background color: `#RGB`, `#RRGGBB`, `#RRGGBBAA` or `transparent` | `#FFFFFF` |
| `-j`, `--jobs` | Images processed at once with several inputs | number of CPUs |
| `-v`, `--version` | Print the version | |
| `-h`, `-?`, `--help` | Show help | |

### Sizing

- **No size given:** the image keeps its dimensions and is only converted.
- **Only a width or only a height:** the other side follows the aspect ratio. No padding or cropping happens.
- **Both width and height** (or `-s WxH`), resized according to `--mode`:
  - `fit` scales the image, up or down, to fit inside the box and centers it on a canvas of the pad color. Transparent areas of the image show the pad color too; use `-p transparent` to keep them transparent.
  - `fill` scales the image to cover the box and crops the excess around the center, or around `--anchor`.
  - `stretch` scales the image to exactly the box, ignoring its aspect ratio.
- **A percentage** (`-s 50%`) scales both sides; **`--max N`** sets the longer side to N.
- **`--no-upscale`** never enlarges: an image that already fits within the requested size keeps its size (no padding is added); `fill` and `stretch` shrink the box to the image instead of enlarging it.

`--target-size` searches the quality setting (about seven encodes) for the largest file that is not over the limit. `KB`, `MB` and `GB` are decimal (1 KB = 1000 bytes), so the result fits a limit stated either way; use `KiB`/`MiB` for binary units. If even quality 1 is too big, pixr fails without writing anything; make the image smaller too.

Output is limited to 65535 pixels per side and 268 megapixels. ICO output is limited to 256x256 and ICNS output must be square, at least 32x32.

### Transparency

Transparency is kept in PNG, GIF, TIFF, WebP, AVIF, JPEG XL, ICO and ICNS output. JPEG and BMP have no alpha channel, so transparent areas are filled with the pad color (white by default, or white when the pad color is itself transparent).

### Examples

Resize an image to fit within 800x600 pixels:
```
pixr input.jpg output.jpg -s 800x600
```

Make an exact 300x300 thumbnail, cropping the excess:
```
pixr input.png thumb.jpg -s 300x300 -m fill -q 90
```

Put a logo on a dark square:
```
pixr logo.png icon.png -s 256x256 -p "#0d1117"
```

Resize a transparent PNG and keep the transparency in the padding:
```
pixr logo.png logo-square.png -s 512x512 -p transparent
```

Turn a phone photo into a smaller JPEG:
```
pixr IMG_0001.HEIC photo.jpg -w 2048
```

Convert an animated GIF to an animated WebP at half width:
```
pixr anim.gif anim.webp -w 240
```

Shrink photos for the web without enlarging small ones, under 500 KB each:
```
pixr photos/ -o web/ --max 2048 --no-upscale --target-size 500KB -f jpg
```

Crop a portrait to a square, keeping the top:
```
pixr portrait.jpg avatar.jpg -s 512x512 -m fill --anchor top
```

Convert straight from a URL, or in a pipe:
```
pixr https://example.com/banner.png banner.webp -w 1200
curl -s https://example.com/a.png | pixr - -f avif - > a.avif
```

Make a single Windows icon (contains 16 to 256 pixel sizes) and a macOS icon (see `pixr icons` for complete sets):
```
pixr logo.png favicon.ico -s 256x256
pixr logo.png app.icns -s 1024x1024
```

## App icons

`pixr icons` makes every app icon a platform needs from one square image, 1024x1024 or larger:

```
pixr icons logo.png                                   # all platforms into ./icons
pixr icons logo.png -o build/icons --bg "#1e1e2e" --name myapp
pixr icons artwork.png --platform ios,android
```

| Platform | Output | Use it |
| --- | --- | --- |
| `ios` | `ios/AppIcon.appiconset` (single 1024px icon, Xcode 14+) | Replace the `AppIcon` set in your asset catalog |
| `macos` | `macos/AppIcon.icns`, `macos/AppIcon.appiconset` (16 to 1024px) | Asset catalog, or the `.icns` for non-Xcode builds |
| `icon-composer` | `icon-composer/AppIcon.icon` | Xcode 26+: add to the project and set it as the App Icon; Xcode renders the Liquid Glass icon for iOS, iPadOS, macOS and watchOS, plus images for older systems |
| `android` | `android/res` (adaptive icon, themed monochrome layer, round and legacy icons, every density), `android/play-store-512.png` | Copy `res` into `app/src/main`; set `android:icon="@mipmap/ic_launcher"` and `android:roundIcon="@mipmap/ic_launcher_round"` |
| `windows` | `windows/NAME.ico` (16 to 256px) | App or installer icon |
| `linux` | `linux/hicolor/SIZE/apps/NAME.png` (16 to 512px) | Copy into `/usr/share/icons/hicolor` and use `Icon=NAME` in the `.desktop` file |
| `web` | `favicon.ico`, `icon-192.png`, `icon-512.png`, `icon-maskable-512.png`, `apple-touch-icon.png`, `site.webmanifest`, `head.html` | Serve from the site root and paste `head.html` into `<head>` |

How the image is treated depends on whether it has transparency:

- **A logo with transparency** keeps it where the platform allows (Windows, Linux, favicons, macOS). Where an icon must be opaque (iOS, Android's background, Play Store, apple-touch and maskable icons), it is placed on `--bg` (white by default, with a warning) with 10% padding, inside the area every mask keeps. Android also gets a monochrome layer for themed icons, and the Icon Composer document makes the logo a Liquid Glass layer over the background.
- **Opaque artwork** is used edge to edge: the platforms round or mask it themselves. On macOS, which does not, pixr cuts it to the macOS icon shape on the standard grid with a soft shadow. On Android it becomes the adaptive icon's background layer, its edges extended into the margin that parallax effects reveal.

| Flag | Description | Default |
| --- | --- | --- |
| `-o`, `--output` | Output folder | `icons` |
| `--platform` | `ios`, `macos`, `icon-composer`, `android`, `windows`, `linux`, `web` or `all`, comma-separated | `all` |
| `-n`, `--name` | File name for the Linux, Windows and web icons | the input's name |
| `--bg` | Background for icons that must be opaque | white |
| `--padding` | Margin on each side in percent (0-40), or `auto` | `auto`: 10% for logos, 0 for opaque artwork |
| `--macos-shape` | `auto`, `squircle` (always shape) or `none` (use the image as it is) | `auto` |

CI checks the generated sets with Xcode's `actool` and `iconutil` and with Android's `aapt2`. Icon Composer documents are normally designed in layers; from one flat image, pixr makes a single-layer document, which Xcode accepts and renders, but without the depth of a layered design.

## Image info

```
$ pixr info icc.jpg
icc.jpg
  Format:         JPEG
  Size:           96x64
  Transparency:   no
  Color profile:  sRGB built-in (588 B)
  File size:      2.5 KB
```

`--json` prints the same as JSON (an object for one image, an array for several). The size is the displayed size, after EXIF/HEIF rotation. Inputs can be files, folders, patterns, URLs or `-`.

## Supported Image Formats

| Format | Extensions | Read | Write | Notes |
| --- | --- | --- | --- | --- |
| JPEG | `.jpg`, `.jpeg` | yes | yes | EXIF orientation applied; ICC profile kept |
| PNG | `.png` | yes | yes | ICC profile kept |
| GIF | `.gif` | yes | yes | Animation kept |
| BMP | `.bmp` | yes | yes | |
| TIFF | `.tif`, `.tiff` | yes | yes | |
| WebP | `.webp` | yes | yes | Animation kept; `--lossless` |
| AVIF | `.avif` | yes | yes | Animation kept; `--lossless` |
| JPEG XL | `.jxl` | yes | yes | Up to 16 bits per channel; `--lossless` |
| ICO | `.ico` | yes | yes | Writes every standard size up to the requested one |
| ICNS | `.icns` | yes | yes | Writes every size from 16x16 to the requested one; reads the PNG images of modern (macOS 10.7+) files |
| HEIC/HEIF | `.heic`, `.heif` | yes | no | Needs a cgo build (all release binaries have it) |
| JPEG 2000 | `.jp2` | no | no | |

Input formats are detected from the file's contents, so a misnamed file or one without an extension still works. The output format comes from the output file's extension, or from `--format`.

Animated input written to a format that holds a single image keeps only the first frame, with a warning. ICC profiles are not carried into formats other than JPEG and PNG; pixr warns when it drops one.

## License

MIT
