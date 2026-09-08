package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Number of distinct extraction warnings reported per document before the rest
// is summarized.
const maxReportedWarnings = 3

var (
	errUnsupportedFormat = errors.New("unsupported format")
	// errOcrUnavailable marks failures of the OCR backend itself, for example a
	// language pack that is neither installed nor downloadable.
	errOcrUnavailable = errors.New("OCR backend unavailable")
	imageLinkPattern  = regexp.MustCompile(`!\[([^\]]*)\]\(([^)]*)\)`)
	// xberg renders image placeholders as `image_<index>.<format>`, where the
	// index addresses the extracted image of the same position.
	embeddedImagePattern = regexp.MustCompile(`^image_([0-9]+)(?:\.[A-Za-z0-9]+)?$`)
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
	// pages holds the per-page rendering of a paginated source document. It is
	// empty for sources without pages.
	pages []string
	// warnings collects the non-fatal problems the extractor reported.
	warnings []string
}

type extractor interface {
	Extract(path string, format outputFormat, ocr bool) (document, error)
}

func run(opts options, extract extractor, out *printer) error {
	info, err := os.Stat(opts.input)
	if err != nil {
		return fmt.Errorf("Input path does not exist")
	}

	if info.Mode().IsRegular() {
		converted, err := processFile(opts.input, opts.outputRoot, opts.ocr, opts.force, extract, out)
		if err != nil {
			return err
		}
		out.summary(countConverted(converted))
		return nil
	}
	if !info.IsDir() {
		return fmt.Errorf("Input path does not exist")
	}

	converted := 0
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

		switch processed, processErr := processFile(path, outputRoot, opts.ocr, opts.force, extract, out); {
		case processErr == nil:
			converted += countConverted(processed)
		case errors.Is(processErr, errUnsupportedFormat):
			out.skipped("Info: skipping %s (unsupported format)", path)
		default:
			out.warn("skipping %s: %v", path, processErr)
			hadErrors = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	out.summary(converted)
	if hadErrors {
		return fmt.Errorf("One or more files could not be converted")
	}
	return nil
}

func countConverted(converted bool) int {
	if converted {
		return 1
	}
	return 0
}

// processFile converts one document and reports whether it wrote an output
// file. A document that is already up to date counts as not converted.
func processFile(inputPath, outputRoot string, ocr, force bool, extract extractor, out *printer) (bool, error) {
	if !force && isUpToDate(inputPath, outputRoot) {
		out.skipped("Skipping (up to date): %s", inputPath)
		return false, nil
	}
	out.progress(inputPath)

	result, err := extractWithFallback(inputPath, ocr, extract, out)
	if err != nil {
		return false, err
	}
	reportWarnings(inputPath, result.warnings, out)

	base := fileStem(inputPath)
	if base == "" {
		base = "output"
	}
	if err := os.MkdirAll(outputRoot, 0o755); err != nil {
		return false, err
	}

	// The slot of an image whose data the extractor did not deliver stays empty
	// so that the remaining placeholders keep addressing the right file.
	imageFilenames := make([]string, 0, len(result.images))
	if result.images != nil {
		imageDir := filepath.Join(outputRoot, base+"_files")
		if err := os.MkdirAll(imageDir, 0o755); err != nil {
			return false, err
		}
		for i, image := range result.images {
			if len(image.data) == 0 {
				imageFilenames = append(imageFilenames, "")
				continue
			}
			filename := fmt.Sprintf("image_%d.%s", i, image.format)
			if err := os.WriteFile(filepath.Join(imageDir, filename), image.data, 0o666); err != nil {
				return false, err
			}
			imageFilenames = append(imageFilenames, filename)
		}
	}

	content := postProcess(result.content, result.pages)
	content = rewriteImageLinks(content, base, imageFilenames)
	title := strings.ReplaceAll(base, "_", " ")
	document := fmt.Sprintf("---\ntitle: %s\n---\n\n%s\n", title, content)
	if err := os.WriteFile(filepath.Join(outputRoot, base+".md"), []byte(document), 0o666); err != nil {
		return false, err
	}
	return true, nil
}

// reportWarnings prints the extractor warnings of one document. Warnings that
// differ only in the numbers they mention are folded into a single line,
// because a failing OCR backend reports the same problem once per page.
func reportWarnings(inputPath string, warnings []string, out *printer) {
	counts := make(map[string]int)
	var order []string
	for _, warning := range warnings {
		key := digitRunPattern.ReplaceAllString(strings.TrimSpace(warning), "N")
		if counts[key] == 0 {
			order = append(order, key)
		}
		counts[key]++
	}
	for index, key := range order {
		if index == maxReportedWarnings {
			out.warn("%s: %d further warnings suppressed", inputPath, len(order)-index)
			return
		}
		if counts[key] > 1 {
			out.warn("%s: %s (%d occurrences)", inputPath, key, counts[key])
			continue
		}
		out.warn("%s: %s", inputPath, key)
	}
}

func extractWithFallback(inputPath string, ocr bool, extract extractor, out *printer) (result document, err error) {
	result, panicked, panicMessage, err := callExtractor(inputPath, outputMarkdown, ocr, extract)
	// A missing OCR backend must not cost the whole document: the pages with a
	// text layer are still worth extracting.
	if !panicked && err != nil && ocr && errors.Is(err, errOcrUnavailable) {
		out.warn("OCR is unavailable for %s, extracting without OCR: %v", inputPath, err)
		ocr = false
		result, panicked, panicMessage, err = callExtractor(inputPath, outputMarkdown, ocr, extract)
	}
	if !panicked {
		if err != nil {
			return document{}, fmt.Errorf("Failed to extract %s: %w", inputPath, err)
		}
		return result, nil
	}

	out.warn("Markdown extraction panicked for %s, retrying as plain text: %s", inputPath, panicMessage)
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

// rewriteImageLinks points the placeholder links that xberg emits at the image
// files written next to the Markdown document.
//
// Most extractors name the placeholder after the position of the image in the
// result, which makes the mapping exact. Some documents yield placeholders with
// an empty target instead; those are filled from the remaining images in
// document order. Links that address anything else, such as an external URL,
// are left untouched.
func rewriteImageLinks(content, base string, filenames []string) string {
	if len(filenames) == 0 {
		return content
	}
	used := make([]bool, len(filenames))
	link := func(index int) (string, bool) {
		if filenames[index] == "" {
			return "", false
		}
		used[index] = true
		return base + "_files/" + filenames[index], true
	}

	content = replaceImageTargets(content, func(target string) (string, bool) {
		index, ok := embeddedImageIndex(target)
		if !ok || index >= len(filenames) {
			return "", false
		}
		return link(index)
	})

	next := 0
	return replaceImageTargets(content, func(target string) (string, bool) {
		if strings.TrimSpace(target) != "" {
			return "", false
		}
		for next < len(used) && (used[next] || filenames[next] == "") {
			next++
		}
		if next == len(used) {
			return "", false
		}
		return link(next)
	})
}

// replaceImageTargets rewrites the target of every Markdown image whose target
// rewrite reports as replaceable.
func replaceImageTargets(content string, rewrite func(target string) (string, bool)) string {
	return imageLinkPattern.ReplaceAllStringFunc(content, func(match string) string {
		parts := imageLinkPattern.FindStringSubmatch(match)
		target, ok := rewrite(parts[2])
		if !ok {
			return match
		}
		return fmt.Sprintf("![%s](%s)", parts[1], target)
	})
}

func embeddedImageIndex(target string) (int, bool) {
	match := embeddedImagePattern.FindStringSubmatch(strings.TrimSpace(target))
	if match == nil {
		return 0, false
	}
	index, err := strconv.Atoi(match[1])
	if err != nil {
		return 0, false
	}
	return index, true
}
