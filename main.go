package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/pflag"
	xberg "github.com/xberg-io/xberg/packages/go"
)

const version = "0.3.0"

type options struct {
	input      string
	outputRoot string
	ocr        bool
	force      bool
	verbose    bool
	mute       bool
}

func main() {
	if err := runCLI(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", paint(useColor(os.Stderr), ansiRed+ansiBold, "Error:"), err)
		var parseErr cliParseError
		if errors.As(err, &parseErr) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

type cliParseError struct{ error }

func runCLI(args []string, stdout, stderr io.Writer) error {
	opts, done, err := parseArgs(args, stdout, stderr)
	if err != nil || done {
		return err
	}
	return run(opts, xbergExtractor{}, newPrinter(stdout, stderr, opts.verbose, opts.mute))
}

func parseArgs(args []string, stdout, stderr io.Writer) (options, bool, error) {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		switch arg {
		case "--help", "-h":
			printUsage(stdout)
			return options{}, true, nil
		case "--version", "-V":
			fmt.Fprintf(stdout, "markdownify %s\n", version)
			return options{}, true, nil
		}
	}

	var opts options
	fs := pflag.NewFlagSet("markdownify", pflag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.SetInterspersed(true)
	fs.StringVarP(&opts.outputRoot, "output", "o", "./out", "Output directory")
	fs.BoolVar(&opts.ocr, "ocr", false, "Enable OCR for scanned documents and images")
	fs.BoolVar(&opts.force, "force", false, "Re-render all documents, ignoring up-to-date checks")
	fs.BoolVar(&opts.verbose, "verbose", false, "Also report documents that were skipped")
	fs.BoolVar(&opts.mute, "mute", false, "Suppress all output except warnings")
	fs.Usage = func() {
		printUsage(fs.Output())
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, pflag.ErrHelp) {
			return options{}, true, nil
		}
		return options{}, false, cliParseError{err}
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return options{}, false, cliParseError{fmt.Errorf("expected exactly one input path")}
	}
	if opts.verbose && opts.mute {
		return options{}, false, cliParseError{fmt.Errorf("--verbose and --mute cannot be combined")}
	}
	opts.input = fs.Arg(0)
	return opts, false, nil
}

func printUsage(output io.Writer) {
	fmt.Fprintln(output, "Usage: markdownify [OPTIONS] <INPUT>")
	fmt.Fprintln(output, "\nArguments:\n  <INPUT>  Input file or folder")
	fmt.Fprintln(output, "\nOptions:")
	fmt.Fprintln(output, "  -o, --output <DIR>  Output directory [default: ./out]")
	fmt.Fprintln(output, "      --ocr           Enable OCR for scanned documents and images")
	fmt.Fprintln(output, "      --force         Re-render all documents, ignoring up-to-date checks")
	fmt.Fprintln(output, "      --verbose       Also report documents that were skipped")
	fmt.Fprintln(output, "      --mute          Suppress all output except warnings")
	fmt.Fprintln(output, "  -h, --help          Print help")
	fmt.Fprintln(output, "  -V, --version       Print version")
}

type xbergExtractor struct{}

func (xbergExtractor) Extract(path string, format outputFormat, ocr bool) (document, error) {
	xbergFormat := xberg.OutputFormatMarkdown
	if format == outputPlain {
		xbergFormat = xberg.OutputFormatPlain
	}

	config := xberg.ExtractionConfig{
		OutputFormat:    &xbergFormat,
		DisableOcr:      !ocr,
		MaxArchiveDepth: xberg.Ptr(uint(3)),
		ContentFilter: &xberg.ContentFilterConfig{
			StripRepeatingText: xberg.Ptr(true),
		},
		Images: &xberg.ImageExtractionConfig{
			ExtractImages:      xberg.Ptr(true),
			InjectPlaceholders: xberg.Ptr(true),
			// Inline images are logos, diagrams and numbering glyphs. OCRing
			// each of them costs a lot and, when the language data is missing,
			// produces one failure warning per image.
			RunOcrOnImages: xberg.Ptr(false),
		},
		// The per-page rendering drives the running header and footer detection
		// in postProcess; xberg only strips furniture that repeats verbatim.
		Pages: &xberg.PageConfig{ExtractPages: true},
	}
	if ocr {
		config.Ocr = &xberg.OcrConfig{
			Backend:  xberg.Ptr("tesseract"),
			Language: []string{"deu", "eng"},
		}
		config.OcrStrategy = xberg.OcrStrategyScannedPages{MinConfidence: 0.7}
	}

	kind := xberg.ExtractInputKindURI
	input := xberg.ExtractInput{Kind: &kind, URI: &path}
	result, err := xberg.Extract(input, config)
	if err != nil {
		return document{}, classifyExtractionError(err.Error())
	}
	if len(result.Errors) > 0 {
		item := result.Errors[0]
		return document{}, classifyExtractionError(strings.TrimSpace(item.ErrorType + ": " + item.Message))
	}
	if len(result.Results) == 0 {
		return document{}, fmt.Errorf("extraction produced no results")
	}

	extracted := result.Results[0]
	doc := document{content: extracted.Content}
	if extracted.Images != nil {
		doc.images = make([]extractedImage, 0, len(extracted.Images))
	}
	for _, image := range extracted.Images {
		doc.images = append(doc.images, extractedImage{data: image.Data, format: image.Format})
	}
	for _, page := range extracted.Pages {
		doc.pages = append(doc.pages, page.Content)
	}
	for _, warning := range extracted.ProcessingWarnings {
		doc.warnings = append(doc.warnings, strings.TrimSpace(warning.Source+": "+warning.Message))
	}
	return doc, nil
}

func classifyExtractionError(message string) error {
	normalized := strings.ToLower(strings.ReplaceAll(message, "-", "_"))
	if strings.Contains(normalized, "unsupported_format") || strings.Contains(normalized, "unsupported format") {
		return fmt.Errorf("%w: %s", errUnsupportedFormat, message)
	}
	if strings.Contains(normalized, "ocr error") || strings.Contains(normalized, "tesseract") {
		return fmt.Errorf("%w: %s", errOcrUnavailable, message)
	}
	return errors.New(message)
}
