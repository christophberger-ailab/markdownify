package main

import (
	"bytes"
	"errors"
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
		content: "before ![first](embedded:1) middle ![second](embedded:2) after ![third](embedded:3)",
		images: []extractedImage{
			{data: []byte("one"), format: "png"},
			{data: []byte("two"), format: "jpg"},
		},
	}}
	output := filepath.Join(root, "out")

	if err := processFile(input, output, false, false, extract, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}

	markdown, err := os.ReadFile(filepath.Join(output, "my_document.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := "---\ntitle: my document\n---\n\nbefore ![](my_document_files/image_0.png) middle ![](my_document_files/image_1.jpg) after ![](missing_image)"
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

func TestProcessFileCreatesDirectoryForPresentEmptyImageList(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	input := filepath.Join(root, "document.txt")
	if err := os.WriteFile(input, []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	extract := &fakeExtractor{document: document{content: "converted", images: []extractedImage{}}}
	output := filepath.Join(root, "out")

	if err := processFile(input, output, false, false, extract, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(output, "document_files")); err != nil || !info.IsDir() {
		t.Fatalf("empty image directory was not created: %v", err)
	}
}

func TestRewriteImageLinksAppendsImagesWithoutPlaceholders(t *testing.T) {
	t.Parallel()

	got := rewriteImageLinks("converted text", "document", []string{"image_0.png", "image_1.jpeg"})
	want := "converted text\n\n## Extracted images\n\n![](document_files/image_0.png)\n\n![](document_files/image_1.jpeg)"
	if got != want {
		t.Fatalf("markdown mismatch\nwant: %q\n got: %q", want, got)
	}
}

func TestStripRepeatedPageFooters(t *testing.T) {
	t.Parallel()

	input := "**first www.example.de Seite 1/3**\n\n**www.example.de Seite 2 /3**\n\n**last www.example.de Seite 3/3**"
	want := "**first**\n\n**last**"
	if got := stripRepeatedPageFooters(input); got != want {
		t.Fatalf("content mismatch\nwant: %q\n got: %q", want, got)
	}
}

func TestStripRepeatedPageFootersRequiresRepetition(t *testing.T) {
	t.Parallel()

	input := "See www.example.de Seite 1/2 for details."
	if got := stripRepeatedPageFooters(input); got != input {
		t.Fatalf("content changed: %q", got)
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

	err := run(options{input: input, outputRoot: filepath.Join(root, "out")}, extract, &stdout, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "out", "nested", "document.md")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "Info: skipping ") {
		t.Fatalf("missing unsupported-format message: %q", stdout.String())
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

	if err := processFile(input, output, false, false, extract, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(extract.calls) != 0 {
		t.Fatalf("extract called %d times, want 0", len(extract.calls))
	}
	if err := processFile(input, output, false, true, extract, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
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

	result, err := extractWithFallback("document.pdf", false, extract, &stderr)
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

	_, err := extractWithFallback("document.pdf", false, extract, &bytes.Buffer{})
	if err == nil || err.Error() != "Failed to extract document.pdf: broken" {
		t.Fatalf("normal extraction error = %v", err)
	}

	extract.panicOn = map[outputFormat]string{outputMarkdown: "renderer failed"}
	_, err = extractWithFallback("document.pdf", false, extract, &bytes.Buffer{})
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

	err := run(options{input: root, outputRoot: output}, extract, &bytes.Buffer{}, &stderr)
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
