package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/i-rocky/pixr/pkg/image"
	"github.com/spf13/cobra"
)

// isBatch reports whether the arguments ask for images written into an
// output folder: -o names a folder (an existing one, or a path ending in a
// slash), an input is a folder or an unexpanded glob, or there are several
// inputs.
func isBatch(args []string, o options) bool {
	if o.output != "" && o.output != image.Stdio && isDirTarget(o.output) {
		return true
	}
	inputs := args
	if o.output == "" && len(args) > 0 {
		inputs = args[:len(args)-1] // the last argument is the output
		if o.input != "" {
			inputs = nil
		}
	}
	if o.input != "" {
		inputs = append(inputs, o.input)
	}
	for _, in := range inputs {
		if isDir(in) || (strings.ContainsAny(in, "*?[") && !exists(in)) {
			return true
		}
	}
	return len(args) > 2 || (len(args) == 2 && o.output != "" && o.input == "")
}

func isDirTarget(path string) bool {
	return strings.HasSuffix(path, "/") || strings.HasSuffix(path, string(os.PathSeparator)) || isDir(path)
}

type job struct {
	input, output string
}

func runBatch(cmd *cobra.Command, o options, args []string, popts image.ProcessOptions) error {
	inputs := args
	if o.output == "" && len(args) >= 2 && o.input == "" && isDir(args[len(args)-1]) {
		// pixr a.jpg b.jpg existing-folder
		o.output, inputs = args[len(args)-1], args[:len(args)-1]
	}
	if o.output == "" || o.output == image.Stdio {
		return fmt.Errorf("several inputs need an output folder: add -o DIR/")
	}
	if exists(o.output) && !isDir(o.output) {
		return fmt.Errorf("the output %s is a file, but several inputs need an output folder", o.output)
	}
	if !isDirTarget(o.output) && image.IsImageFile(o.output) {
		return fmt.Errorf("several inputs need an output folder, but %s looks like a file name (write %s/ to use it as a folder)", o.output, o.output)
	}
	if o.input != "" {
		inputs = append([]string{o.input}, inputs...)
	}
	files, err := expandInputs(inputs)
	if err != nil {
		return err
	}
	jobs, err := planJobs(files, o.output, o.format)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(o.output, 0o755); err != nil {
		return fmt.Errorf("failed to create output folder: %w", err)
	}

	workers := o.jobs
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	workers = min(workers, len(jobs))

	type outcome struct {
		res *image.Result
		err error
	}
	results := make([]chan outcome, len(jobs))
	for i := range results {
		results[i] = make(chan outcome, 1)
	}
	queue := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range queue {
				res, err := image.Process(jobs[i].input, jobs[i].output, popts)
				results[i] <- outcome{res, err}
			}
		}()
	}
	go func() {
		for i := range jobs {
			queue <- i
		}
		close(queue)
	}()

	// Report in input order as results arrive.
	failed := 0
	stdout, stderr := cmd.OutOrStdout(), cmd.ErrOrStderr()
	for i, j := range jobs {
		r := <-results[i]
		if r.err != nil {
			failed++
			fmt.Fprintf(stderr, "Error: %s: %v\n", j.input, r.err)
			continue
		}
		report(cmd, stdout, j.output, r.res, popts)
	}
	wg.Wait()
	if failed > 0 {
		return fmt.Errorf("%d of %d images failed", failed, len(jobs))
	}
	return nil
}

// expandInputs expands folders (their image files, not recursively) and
// glob patterns the shell did not expand (as on Windows).
func expandInputs(inputs []string) ([]string, error) {
	var files []string
	for _, in := range inputs {
		switch {
		case in == image.Stdio:
			return nil, fmt.Errorf("standard input (-) can only be used with a single input")
		case image.IsURL(in):
			files = append(files, in)
		case isDir(in):
			entries, err := os.ReadDir(in)
			if err != nil {
				return nil, err
			}
			n := 0
			for _, e := range entries {
				if !e.IsDir() && image.IsImageFile(e.Name()) {
					files = append(files, filepath.Join(in, e.Name()))
					n++
				}
			}
			if n == 0 {
				return nil, fmt.Errorf("no images found in folder %s", in)
			}
		case strings.ContainsAny(in, "*?[") && !exists(in):
			matches, err := filepath.Glob(in)
			if err != nil {
				return nil, fmt.Errorf("invalid pattern %s: %w", in, err)
			}
			if len(matches) == 0 {
				return nil, fmt.Errorf("no files match %s", in)
			}
			sort.Strings(matches)
			files = append(files, matches...)
		default:
			files = append(files, in)
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("input file is required")
	}
	return files, nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// planJobs names each output: the input's base name in outDir, with the
// extension of --format if given. Two inputs may not share an output.
func planJobs(files []string, outDir, format string) ([]job, error) {
	ext := ""
	if format != "" {
		f, err := image.ParseFormat(format)
		if err != nil {
			return nil, err
		}
		ext = "." + image.Ext(f)
	}
	seen := map[string]string{}
	var jobs []job
	for _, in := range files {
		base := filepath.Base(image.SourceName(in))
		if ext != "" {
			base = strings.TrimSuffix(base, filepath.Ext(base)) + ext
		} else if filepath.Ext(base) == "" {
			return nil, fmt.Errorf("%s has no file extension, so its output format is unknown: add --format", in)
		}
		out := filepath.Join(outDir, base)
		key := strings.ToLower(out) // case-insensitive file systems
		if prev, ok := seen[key]; ok {
			return nil, fmt.Errorf("%s and %s would both be written to %s", prev, in, out)
		}
		seen[key] = in
		jobs = append(jobs, job{input: in, output: out})
	}
	return jobs, nil
}
