package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	errUnsupportedFormat = errors.New("unsupported format")
	imageLinkPattern     = regexp.MustCompile(`!\[[^\]]*\]\(([^)]+)\)`)
	pageFooterPattern    = regexp.MustCompile(`(?i)\s*(?:https?://)?www\.[^\s*]+\s+Seite\s+\d+\s*/\s*\d+`)
	emptyBoldLinePattern = regexp.MustCompile(`(?m)^\*{4}\s*\n?`)
)

type outputFormat uint8

const (
	outputMarkdown outputFormat = iota
	outputPlain
)

type extractedImage struct {
	data   []byte
	format string
}

type document struct {
	content string
	images  []extractedImage
}

type extractor interface {
	Extract(path string, format outputFormat, ocr bool) (document, error)
}

func run(opts options, extract extractor, stdout, stderr io.Writer) error {
	info, err := os.Stat(opts.input)
	if err != nil {
		return fmt.Errorf("Input path does not exist")
	}

	if info.Mode().IsRegular() {
		return processFile(opts.input, opts.outputRoot, opts.ocr, opts.force, extract, stdout, stderr)
	}
	if !info.IsDir() {
		return fmt.Errorf("Input path does not exist")
	}

	hadErrors := false
	err = filepath.WalkDir(opts.input, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		relative, relErr := filepath.Rel(opts.input, path)
		if relErr != nil {
			relative = path
		}
		outputRoot := opts.outputRoot
		if parent := filepath.Dir(relative); parent != "." {
			outputRoot = filepath.Join(outputRoot, parent)
		}

		if processErr := processFile(path, outputRoot, opts.ocr, opts.force, extract, stdout, stderr); processErr != nil {
			if errors.Is(processErr, errUnsupportedFormat) {
				fmt.Fprintf(stdout, "Info: skipping %s (unsupported format)\n", path)
			} else {
				fmt.Fprintf(stderr, "Warning: skipping %s: %v\n", path, processErr)
				hadErrors = true
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if hadErrors {
		return fmt.Errorf("One or more files could not be converted")
	}
	return nil
}

func processFile(inputPath, outputRoot string, ocr, force bool, extract extractor, stdout, stderr io.Writer) error {
	if !force && isUpToDate(inputPath, outputRoot) {
		fmt.Fprintf(stdout, "Skipping (up to date): %s\n", inputPath)
		return nil
	}
	fmt.Fprintf(stdout, "Processing: %s\n", inputPath)

	result, err := extractWithFallback(inputPath, ocr, extract, stderr)
	if err != nil {
		return err
	}

	base := fileStem(inputPath)
	if base == "" {
		base = "output"
	}
	if err := os.MkdirAll(outputRoot, 0o755); err != nil {
		return err
	}

	imageFilenames := make([]string, 0, len(result.images))
	if result.images != nil {
		imageDir := filepath.Join(outputRoot, base+"_files")
		if err := os.MkdirAll(imageDir, 0o755); err != nil {
			return err
		}
		for i, image := range result.images {
			filename := fmt.Sprintf("image_%d.%s", i, image.format)
			if err := os.WriteFile(filepath.Join(imageDir, filename), image.data, 0o666); err != nil {
				return err
			}
			imageFilenames = append(imageFilenames, filename)
		}
	}

	content := stripRepeatedPageFooters(result.content)
	content = rewriteImageLinks(content, base, imageFilenames)
	title := strings.ReplaceAll(base, "_", " ")
	frontmatter := fmt.Sprintf("---\ntitle: %s\n---\n\n", title)
	return os.WriteFile(filepath.Join(outputRoot, base+".md"), []byte(frontmatter+content), 0o666)
}

func extractWithFallback(inputPath string, ocr bool, extract extractor, stderr io.Writer) (result document, err error) {
	result, panicked, panicMessage, err := callExtractor(inputPath, outputMarkdown, ocr, extract)
	if !panicked {
		if err != nil {
			return document{}, fmt.Errorf("Failed to extract %s: %w", inputPath, err)
		}
		return result, nil
	}

	fmt.Fprintf(stderr, "Warning: Markdown extraction panicked for %s, retrying as plain text: %s\n", inputPath, panicMessage)
	result, panicked, panicMessage, err = callExtractor(inputPath, outputPlain, ocr, extract)
	if panicked {
		return document{}, fmt.Errorf("Extraction panicked even in text fallback: %s", panicMessage)
	}
	if err != nil {
		return document{}, fmt.Errorf("Failed to extract %s as text: %w", inputPath, err)
	}
	return result, nil
}

func callExtractor(inputPath string, format outputFormat, ocr bool, extract extractor) (result document, panicked bool, panicMessage string, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			panicked = true
			panicMessage = fmt.Sprint(recovered)
		}
	}()
	result, err = extract.Extract(inputPath, format, ocr)
	return result, false, "", err
}

func isUpToDate(inputPath, outputRoot string) bool {
	base := fileStem(inputPath)
	source, err := os.Stat(inputPath)
	if err != nil {
		return false
	}
	destination, err := os.Stat(filepath.Join(outputRoot, base+".md"))
	if err != nil {
		return false
	}
	return !destination.ModTime().Before(source.ModTime())
}

func fileStem(path string) string {
	name := filepath.Base(path)
	extension := filepath.Ext(name)
	if extension == name {
		return name
	}
	return strings.TrimSuffix(name, extension)
}

func rewriteImageLinks(content, base string, filenames []string) string {
	if len(filenames) == 0 {
		return content
	}
	index := 0
	rewritten := imageLinkPattern.ReplaceAllStringFunc(content, func(string) string {
		if index >= len(filenames) {
			return "![](missing_image)"
		}
		link := fmt.Sprintf("![](%s_files/%s)", base, filenames[index])
		index++
		return link
	})
	if index == len(filenames) {
		return rewritten
	}

	var links strings.Builder
	links.WriteString(strings.TrimRight(rewritten, "\n"))
	links.WriteString("\n\n## Extracted images\n\n")
	for ; index < len(filenames); index++ {
		fmt.Fprintf(&links, "![](%s_files/%s)\n\n", base, filenames[index])
	}
	return strings.TrimRight(links.String(), "\n")
}

func stripRepeatedPageFooters(content string) string {
	if len(pageFooterPattern.FindAllStringIndex(content, 3)) < 3 {
		return content
	}
	content = pageFooterPattern.ReplaceAllString(content, "")
	return emptyBoldLinePattern.ReplaceAllString(content, "")
}
