package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeExtractor struct {
	document document
	err      error
	calls    []outputFormat
	panicOn  map[outputFormat]string
}

func (f *fakeExtractor) Extract(_ string, format outputFormat, _ bool) (document, error) {
	f.calls = append(f.calls, format)
	if message := f.panicOn[format]; message != "" {
		panic(message)
	}
	return f.document, f.err
}

func TestProcessFileWritesFrontmatterImagesAndRewrittenLinks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	input := filepath.Join(root, "my_document.pdf")
	if err := os.WriteFile(input, []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	extract := &fakeExtractor{document: document{
		content: "before ![first](image_0.png) middle ![second](image_1.jpg) after ![third](image_9.png) and ![](https://example.com/logo.png)",
		images: []extractedImage{
			{data: []byte("one"), format: "png"},
			{data: []byte("two"), format: "jpg"},
		},
	}}
	output := filepath.Join(root, "out")

	if _, err := processFile(input, output, false, false, extract, quietPrinter()); err != nil {
		t.Fatal(err)
	}

	markdown, err := os.ReadFile(filepath.Join(output, "my_document.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := "---\ntitle: my document\n---\n\nbefore ![first](my_document_files/image_0.png) middle " +
		"![second](my_document_files/image_1.jpg) after ![third](image_9.png) and ![](https://example.com/logo.png)\n"
	if string(markdown) != want {
		t.Fatalf("markdown mismatch\nwant: %q\n got: %q", want, markdown)
	}
	for filename, want := range map[string]string{"image_0.png": "one", "image_1.jpg": "two"} {
		data, err := os.ReadFile(filepath.Join(output, "my_document_files", filename))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != want {
			t.Errorf("%s = %q, want %q", filename, data, want)
		}
	}
}

func TestProcessFileReportsRepeatedWarningsOnce(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	input := filepath.Join(root, "document.pdf")
	if err := os.WriteFile(input, []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	extract := &fakeExtractor{document: document{
		content: "converted",
		warnings: []string{
			"image_ocr: Image 1 OCR failed: missing language pack",
			"image_ocr: Image 2 OCR failed: missing language pack",
			"chunking: skipped",
		},
	}}
	var stderr bytes.Buffer

	if _, err := processFile(input, filepath.Join(root, "out"), false, false, extract, testPrinter(&bytes.Buffer{}, &stderr)); err != nil {
		t.Fatal(err)
	}
	report := stderr.String()
	if strings.Count(report, "OCR failed") != 1 || !strings.Contains(report, "(2 occurrences)") {
		t.Fatalf("repeated warnings were not folded: %q", report)
	}
	if !strings.Contains(report, "chunking: skipped") {
		t.Fatalf("distinct warning missing: %q", report)
	}
}

func TestProcessFileCreatesDirectoryForPresentEmptyImageList(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	input := filepath.Join(root, "document.txt")
	if err := os.WriteFile(input, []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	extract := &fakeExtractor{document: document{content: "converted", images: []extractedImage{}}}
	output := filepath.Join(root, "out")

	if _, err := processFile(input, output, false, false, extract, quietPrinter()); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(output, "document_files")); err != nil || !info.IsDir() {
		t.Fatalf("empty image directory was not created: %v", err)
	}
}

func TestRewriteImageLinksKeepsForeignTargets(t *testing.T) {
	t.Parallel()

	content := "![](image_1.jpeg) ![alt](media/image1.png) ![](image_5.png)"
	got := rewriteImageLinks(content, "document", []string{"image_0.png", "image_1.jpeg"})
	want := "![](document_files/image_1.jpeg) ![alt](media/image1.png) ![](image_5.png)"
	if got != want {
		t.Fatalf("markdown mismatch\nwant: %q\n got: %q", want, got)
	}
}

func TestRewriteImageLinksFillsEmptyTargetsInDocumentOrder(t *testing.T) {
	t.Parallel()

	content := "![]() ![](image_2.png) ![caption]()"
	got := rewriteImageLinks(content, "document", []string{"image_0.png", "image_1.png", "image_2.png"})
	want := "![](document_files/image_0.png) ![](document_files/image_2.png) ![caption](document_files/image_1.png)"
	if got != want {
		t.Fatalf("markdown mismatch\nwant: %q\n got: %q", want, got)
	}
}

func TestRunMirrorsDirectoriesAndContinuesAfterUnsupportedFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	input := filepath.Join(root, "in")
	if err := os.MkdirAll(filepath.Join(input, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(input, "nested", "document.txt"), filepath.Join(input, "ignored.bin")} {
		if err := os.WriteFile(path, []byte("source"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	extract := extractorFunc(func(path string, _ outputFormat, _ bool) (document, error) {
		if strings.HasSuffix(path, ".bin") {
			return document{}, errUnsupportedFormat
		}
		return document{content: "converted"}, nil
	})
	var stdout bytes.Buffer

	opts := options{input: input, outputRoot: filepath.Join(root, "out"), verbose: true}
	err := run(opts, extract, optionPrinter(opts, &stdout, &bytes.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "out", "nested", "document.md")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "Info: skipping ") {
		t.Fatalf("missing unsupported-format message: %q", stdout.String())
	}
	if !strings.Contains(stdout.String(), "Converted 1 document\n") {
		t.Fatalf("missing conversion count: %q", stdout.String())
	}
}

func TestRunReportsSkippedDocumentsOnlyWhenVerbose(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	input := filepath.Join(root, "in")
	if err := os.MkdirAll(input, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"document.txt", "ignored.bin"} {
		if err := os.WriteFile(filepath.Join(input, name), []byte("source"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	extract := extractorFunc(func(path string, _ outputFormat, _ bool) (document, error) {
		if strings.HasSuffix(path, ".bin") {
			return document{}, errUnsupportedFormat
		}
		return document{content: "converted"}, nil
	})
	opts := options{input: input, outputRoot: filepath.Join(root, "out")}

	var first bytes.Buffer
	if err := run(opts, extract, optionPrinter(opts, &first, &bytes.Buffer{})); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(first.String(), "skipping") {
		t.Fatalf("unsupported format was reported without --verbose: %q", first.String())
	}

	// The second run finds the output up to date and has nothing left to convert.
	var second bytes.Buffer
	if err := run(opts, extract, optionPrinter(opts, &second, &bytes.Buffer{})); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(second.String(), "Skipping") {
		t.Fatalf("up-to-date document was reported without --verbose: %q", second.String())
	}
	if !strings.Contains(second.String(), "Converted 0 documents\n") {
		t.Fatalf("missing conversion count: %q", second.String())
	}

	opts.verbose = true
	var third bytes.Buffer
	if err := run(opts, extract, optionPrinter(opts, &third, &bytes.Buffer{})); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(third.String(), "Skipping (up to date): ") {
		t.Fatalf("--verbose did not report the up-to-date document: %q", third.String())
	}
	if !strings.Contains(third.String(), "Info: skipping ") {
		t.Fatalf("--verbose did not report the unsupported format: %q", third.String())
	}
}

func TestRunMutePrintsWarningsOnly(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	input := filepath.Join(root, "in")
	if err := os.MkdirAll(input, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bad.txt", "good.txt"} {
		if err := os.WriteFile(filepath.Join(input, name), []byte("source"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	extract := extractorFunc(func(path string, _ outputFormat, _ bool) (document, error) {
		if filepath.Base(path) == "bad.txt" {
			return document{}, errors.New("broken")
		}
		return document{content: "converted"}, nil
	})
	var stdout, stderr bytes.Buffer

	opts := options{input: input, outputRoot: filepath.Join(root, "out"), mute: true}
	if err := run(opts, extract, optionPrinter(opts, &stdout, &stderr)); err == nil {
		t.Fatal("failing document did not produce an error")
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "Warning: skipping ") {
		t.Fatalf("stderr = %q, want the warning", stderr.String())
	}
}

func TestProcessFileSkipsUpToDateOutputUnlessForced(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	input := filepath.Join(root, "document.txt")
	output := filepath.Join(root, "out")
	if err := os.Mkdir(output, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(output, "document.md"), []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(output, "document.md"), future, future); err != nil {
		t.Fatal(err)
	}
	extract := &fakeExtractor{document: document{content: "new"}}

	converted, err := processFile(input, output, false, false, extract, quietPrinter())
	if err != nil {
		t.Fatal(err)
	}
	if converted {
		t.Fatal("up-to-date document was reported as converted")
	}
	if len(extract.calls) != 0 {
		t.Fatalf("extract called %d times, want 0", len(extract.calls))
	}
	converted, err = processFile(input, output, false, true, extract, quietPrinter())
	if err != nil {
		t.Fatal(err)
	}
	if !converted {
		t.Fatal("forced document was not reported as converted")
	}
	if len(extract.calls) != 1 {
		t.Fatalf("extract called %d times, want 1", len(extract.calls))
	}
}

func TestExtractWithFallbackRetriesOnlyAfterPanic(t *testing.T) {
	t.Parallel()
	extract := &fakeExtractor{
		document: document{content: "plain"},
		panicOn:  map[outputFormat]string{outputMarkdown: "renderer failed"},
	}
	var stderr bytes.Buffer

	result, err := extractWithFallback("document.pdf", false, extract, testPrinter(&bytes.Buffer{}, &stderr))
	if err != nil {
		t.Fatal(err)
	}
	if result.content != "plain" {
		t.Fatalf("content = %q, want plain", result.content)
	}
	if len(extract.calls) != 2 || extract.calls[0] != outputMarkdown || extract.calls[1] != outputPlain {
		t.Fatalf("calls = %v, want markdown then plain", extract.calls)
	}
	if !strings.Contains(stderr.String(), "retrying as plain text: renderer failed") {
		t.Fatalf("warning mismatch: %q", stderr.String())
	}
}

func TestExtractWithFallbackUsesRustErrorContext(t *testing.T) {
	t.Parallel()
	extract := &fakeExtractor{err: errors.New("broken")}

	_, err := extractWithFallback("document.pdf", false, extract, quietPrinter())
	if err == nil || err.Error() != "Failed to extract document.pdf: broken" {
		t.Fatalf("normal extraction error = %v", err)
	}

	extract.panicOn = map[outputFormat]string{outputMarkdown: "renderer failed"}
	_, err = extractWithFallback("document.pdf", false, extract, quietPrinter())
	if err == nil || err.Error() != "Failed to extract document.pdf as text: broken" {
		t.Fatalf("fallback extraction error = %v", err)
	}
}

func TestRunReportsDirectoryFailuresAfterProcessingAllFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, name := range []string{"bad.txt", "good.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("source"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	extract := extractorFunc(func(path string, _ outputFormat, _ bool) (document, error) {
		if filepath.Base(path) == "bad.txt" {
			return document{}, errors.New("broken")
		}
		return document{content: "converted"}, nil
	})
	output := filepath.Join(t.TempDir(), "out")
	var stderr bytes.Buffer

	err := run(options{input: root, outputRoot: output}, extract, testPrinter(&bytes.Buffer{}, &stderr))
	if err == nil || err.Error() != "One or more files could not be converted" {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(output, "good.md")); statErr != nil {
		t.Fatalf("good file was not processed: %v", statErr)
	}
	if !strings.Contains(stderr.String(), "Warning: skipping ") {
		t.Fatalf("warning mismatch: %q", stderr.String())
	}
}

func TestClassifyExtractionError(t *testing.T) {
	t.Parallel()
	if !errors.Is(classifyExtractionError("unsupported_format: unknown extension"), errUnsupportedFormat) {
		t.Fatal("unsupported error was not classified")
	}
	if errors.Is(classifyExtractionError("parsing_error: corrupt file"), errUnsupportedFormat) {
		t.Fatal("parsing error was classified as unsupported")
	}
	if !errors.Is(classifyExtractionError("OCR error: Tesseract OCR failed"), errOcrUnavailable) {
		t.Fatal("OCR error was not classified")
	}
}

func TestExtractWithFallbackRetriesWithoutOcr(t *testing.T) {
	t.Parallel()
	extract := &ocrAwareExtractor{}
	var stderr bytes.Buffer

	result, err := extractWithFallback("scan.pdf", true, extract, testPrinter(&bytes.Buffer{}, &stderr))
	if err != nil {
		t.Fatal(err)
	}
	if result.content != "text layer" {
		t.Fatalf("content = %q, want the text layer", result.content)
	}
	if extract.attempts != 2 {
		t.Fatalf("attempts = %d, want 2", extract.attempts)
	}
	if !strings.Contains(stderr.String(), "OCR is unavailable for scan.pdf") {
		t.Fatalf("warning mismatch: %q", stderr.String())
	}
}

// ocrAwareExtractor fails while OCR is requested and succeeds without it.
type ocrAwareExtractor struct{ attempts int }

func (e *ocrAwareExtractor) Extract(_ string, _ outputFormat, ocr bool) (document, error) {
	e.attempts++
	if ocr {
		return document{}, classifyExtractionError("OCR error: Tesseract initialization failed")
	}
	return document{content: "text layer"}, nil
}

func TestParseArgsAcceptsOptionsAfterInput(t *testing.T) {
	t.Parallel()
	opts, done, err := parseArgs([]string{"document.pdf", "--output", "rendered", "--ocr", "--force"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if done {
		t.Fatal("parse unexpectedly completed without options")
	}
	if opts.input != "document.pdf" || opts.outputRoot != "rendered" || !opts.ocr || !opts.force {
		t.Fatalf("options = %+v", opts)
	}
}

func TestParseArgsWritesHelpToStdout(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	_, done, err := parseArgs([]string{"--help"}, &stdout, &stderr)
	if err != nil || !done {
		t.Fatalf("done = %v, error = %v", done, err)
	}
	if !strings.HasPrefix(stdout.String(), "Usage: markdownify") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestParseArgsTreatsHelpAfterDoubleDashAsInput(t *testing.T) {
	t.Parallel()
	opts, done, err := parseArgs([]string{"--", "--help"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil || done {
		t.Fatalf("done = %v, error = %v", done, err)
	}
	if opts.input != "--help" {
		t.Fatalf("input = %q, want --help", opts.input)
	}
}

func TestParseArgsRejectsVerboseTogetherWithMute(t *testing.T) {
	t.Parallel()
	opts, done, err := parseArgs([]string{"document.pdf", "--verbose"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil || done || !opts.verbose || opts.mute {
		t.Fatalf("options = %+v, done = %v, error = %v", opts, done, err)
	}
	opts, done, err = parseArgs([]string{"document.pdf", "--mute"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil || done || opts.verbose || !opts.mute {
		t.Fatalf("options = %+v, done = %v, error = %v", opts, done, err)
	}

	_, _, err = parseArgs([]string{"document.pdf", "--verbose", "--mute"}, &bytes.Buffer{}, &bytes.Buffer{})
	var parseErr cliParseError
	if !errors.As(err, &parseErr) {
		t.Fatalf("error = %v, want a parse error", err)
	}
}

func TestPrinterColorizesOnlyWhenEnabled(t *testing.T) {
	t.Parallel()
	var plain bytes.Buffer
	testPrinter(&plain, &bytes.Buffer{}).progress("document.pdf")
	if plain.String() != "Processing: document.pdf\n" {
		t.Fatalf("non-terminal output = %q", plain.String())
	}

	var colored bytes.Buffer
	out := testPrinter(&colored, &bytes.Buffer{})
	out.colorStdout = true
	out.progress("document.pdf")
	if colored.String() != ansiCyan+ansiBold+"Processing:"+ansiReset+" document.pdf\n" {
		t.Fatalf("terminal output = %q", colored.String())
	}
}

func TestFileStemPreservesDotfileName(t *testing.T) {
	t.Parallel()
	if got := fileStem("/tmp/.hidden"); got != ".hidden" {
		t.Fatalf("fileStem = %q, want .hidden", got)
	}
}

type extractorFunc func(path string, format outputFormat, ocr bool) (document, error)

func (f extractorFunc) Extract(path string, format outputFormat, ocr bool) (document, error) {
	return f(path, format, ocr)
}

// testPrinter writes to the given buffers and never colorizes, because a
// bytes.Buffer is not a terminal.
func testPrinter(stdout, stderr io.Writer) *printer {
	return newPrinter(stdout, stderr, false, false)
}

// optionPrinter mirrors what runCLI builds for the given flags.
func optionPrinter(opts options, stdout, stderr io.Writer) *printer {
	return newPrinter(stdout, stderr, opts.verbose, opts.mute)
}

func quietPrinter() *printer {
	return testPrinter(io.Discard, io.Discard)
}
