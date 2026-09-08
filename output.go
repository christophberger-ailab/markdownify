package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// ANSI select graphic rendition codes for the progress output.
const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiCyan   = "\x1b[36m"
)

// printer writes the progress report of a run. It decides per stream whether
// the output is colorized and applies the verbosity the flags selected.
type printer struct {
	stdout      io.Writer
	stderr      io.Writer
	verbose     bool
	mute        bool
	colorStdout bool
	colorStderr bool
}

func newPrinter(stdout, stderr io.Writer, verbose, mute bool) *printer {
	return &printer{
		stdout:      stdout,
		stderr:      stderr,
		verbose:     verbose,
		mute:        mute,
		colorStdout: useColor(stdout),
		colorStderr: useColor(stderr),
	}
}

// progress reports a document that is being converted.
func (p *printer) progress(inputPath string) {
	if p.mute {
		return
	}
	fmt.Fprintf(p.stdout, "%s %s\n", paint(p.colorStdout, ansiCyan+ansiBold, "Processing:"), inputPath)
}

// skipped reports a document that was left out for a benign reason. Such
// messages appear only with --verbose, because a re-run over an already
// converted tree would otherwise bury the actual work in skip notices.
func (p *printer) skipped(format string, args ...any) {
	if p.mute || !p.verbose {
		return
	}
	fmt.Fprintln(p.stdout, paint(p.colorStdout, ansiDim, fmt.Sprintf(format, args...)))
}

// warn reports a problem. Warnings survive --mute, which is the whole point of
// that flag.
func (p *printer) warn(format string, args ...any) {
	fmt.Fprintf(p.stderr, "%s %s\n", paint(p.colorStderr, ansiYellow+ansiBold, "Warning:"), fmt.Sprintf(format, args...))
}

// summary closes the run with the number of documents that were converted.
func (p *printer) summary(converted int) {
	if p.mute {
		return
	}
	noun := "documents"
	if converted == 1 {
		noun = "document"
	}
	message := fmt.Sprintf("Converted %d %s", converted, noun)
	fmt.Fprintln(p.stdout, paint(p.colorStdout, ansiGreen+ansiBold, message))
}

func paint(colorize bool, style, text string) string {
	if !colorize || text == "" {
		return text
	}
	return style + text + ansiReset
}

// useColor reports whether writer is an interactive terminal that did not opt
// out of colors.
func useColor(writer io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" || strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return false
	}
	file, ok := writer.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
