# Pixr - Image Manipulation Tool

Pixr is a cross-platform CLI tool for image manipulation written in Go. It resizes (fit, fill, stretch), pads and converts images between formats.

## Features

- Convert between JPEG, PNG, GIF, BMP, TIFF, WebP, AVIF, JPEG XL, ICO and ICNS; read HEIC/HEIF
- Resize with three modes (fit, fill, stretch), scaling up or down
- Keep the original size, or give just a width or a height to keep the aspect ratio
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
pixr -i input.jpg -o output.png -w 800 -H 600
```

Input and output can be given as positional arguments or with `-i`/`-o`. With one positional argument, it fills whichever of the two was not given as a flag.

### Options

| Flag | Description | Default |
| --- | --- | --- |
| `-i`, `--input` | Input image file | |
| `-o`, `--output` | Output image file | |
| `-w`, `--width` | Target width | from the source |
| `-H`, `--height` | Target height | from the source |
| `-s`, `--size` | Target size as `WIDTHxHEIGHT`, `WIDTHx` or `xHEIGHT` (can't be combined with `-w`/`-H`) | |
| `-m`, `--mode` | Resize mode when both sides are set: `fit`, `fill` or `stretch` | `fit` |
| `-q`, `--quality` | Quality for JPEG, WebP, AVIF and JPEG XL (1-100) | `85` |
| `--lossless` | Lossless WebP, AVIF or JPEG XL | off |
| `-f`, `--format` | Output format, overriding the output file's extension | from the extension |
| `-p`, `--pad-color` | Padding and background color: `#RGB`, `#RRGGBB`, `#RRGGBBAA` or `transparent` | `#FFFFFF` |
| `-v`, `--version` | Print the version | |
| `-h`, `-?`, `--help` | Show help | |

### Sizing

- **No size given:** the image keeps its dimensions and is only converted.
- **Only a width or only a height:** the other side follows the aspect ratio. No padding or cropping happens.
- **Both width and height** (or `-s WxH`), resized according to `--mode`:
  - `fit` scales the image, up or down, to fit inside the box and centers it on a canvas of the pad color. Transparent areas of the image show the pad color too; use `-p transparent` to keep them transparent.
  - `fill` scales the image to cover the box and crops the excess around the center.
  - `stretch` scales the image to exactly the box, ignoring its aspect ratio.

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

Make a Windows icon (contains 16 to 256 pixel sizes) and a macOS icon:
```
pixr logo.png favicon.ico -s 256x256
pixr logo.png app.icns -s 1024x1024
```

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
| ICNS | `.icns` | yes | yes | |
| HEIC/HEIF | `.heic`, `.heif` | yes | no | Needs a cgo build (all release binaries have it) |
| JPEG 2000 | `.jp2` | no | no | |

Input formats are detected from the file's contents, so a misnamed file or one without an extension still works. The output format comes from the output file's extension, or from `--format`.

Animated input written to a format that holds a single image keeps only the first frame, with a warning. ICC profiles are not carried into formats other than JPEG and PNG; pixr warns when it drops one.

## License

MIT
