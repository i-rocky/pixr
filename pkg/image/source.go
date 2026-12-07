package image

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

// Stdio is the input or output name that means standard input/output.
const Stdio = "-"

var (
	// MaxInputBytes bounds how much pixr reads from standard input or a URL.
	MaxInputBytes int64 = 512 << 20
	// UserAgent is sent with URL downloads.
	UserAgent = "pixr"
	// HTTPTimeout bounds a whole URL download.
	HTTPTimeout = 2 * time.Minute
	// httpClient is replaceable in tests.
	httpClient = &http.Client{}
)

// IsURL reports whether name is an http or https URL.
func IsURL(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// SourceName returns the file name a source would have on disk: the base
// name of a path, or the last path segment of a URL ("image" when it has none).
func SourceName(name string) string {
	if IsURL(name) {
		u, err := url.Parse(name)
		if err == nil {
			if base := path.Base(u.Path); base != "/" && base != "." && base != "" {
				return base
			}
		}
		return "image"
	}
	return name
}

// ReadSource returns the bytes of a file, of standard input (name "-") or of
// an http(s) URL.
func ReadSource(name string, stdin io.Reader) ([]byte, error) {
	switch {
	case name == Stdio:
		if stdin == nil {
			stdin = os.Stdin
		}
		return readLimited(stdin, "standard input")
	case IsURL(name):
		return download(name)
	default:
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("failed to open file: %w", err)
		}
		return data, nil
	}
}

func readLimited(r io.Reader, what string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxInputBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", what, err)
	}
	if int64(len(data)) > MaxInputBytes {
		return nil, fmt.Errorf("%s is larger than %d MiB", what, MaxInputBytes>>20)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%s is empty", what)
	}
	return data, nil
}

func download(rawURL string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), HTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid URL %s: %w", rawURL, err)
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "image/*,*/*;q=0.8")
	resp, err := httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("failed to download %s: timed out after %s", rawURL, HTTPTimeout)
		}
		return nil, fmt.Errorf("failed to download %s: %w", rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("failed to download %s: %s", rawURL, resp.Status)
	}
	if resp.ContentLength > MaxInputBytes {
		return nil, fmt.Errorf("failed to download %s: it is larger than %d MiB", rawURL, MaxInputBytes>>20)
	}
	return readLimited(resp.Body, rawURL)
}

// Load reads and decodes an image from a file, standard input ("-") or an
// http(s) URL. The format is detected from the data, falling back to the
// file or URL extension.
func Load(name string, stdin io.Reader) (*Picture, error) {
	data, err := ReadSource(name, stdin)
	if err != nil {
		return nil, err
	}
	return decodeSource(name, data)
}

// decodeSource decodes data read from name: the format is sniffed from the
// data, falling back to the name's extension.
func decodeSource(name string, data []byte) (*Picture, error) {
	format, ok := sniffFormat(data)
	if !ok {
		var ferr error
		if name == Stdio {
			return nil, fmt.Errorf("unrecognized image data on standard input")
		}
		format, ferr = FormatFromPath(SourceName(name))
		if ferr != nil {
			return nil, fmt.Errorf("unrecognized image data in %s: %w", name, ferr)
		}
	}
	return Decode(data, format)
}
