# markdownify-go

Go rewrite of `../markdownify`. It recursively converts documents to Markdown through the xberg Go SDK while preserving the original output layout and CLI behavior.

## Rationale

The Rust version was quick to vibecode but when Cargo compiles the Rust project in a WSL VM, it maxes out all CPUs, all memory and swap for minutes, rendering the VM inaccessible. Go compiles in seconds without consuming all CPU resources.

## Requirements

- Go 1.26 or newer
- CGO and a C compiler
- The xberg native library matching the `github.com/xberg-io/xberg/packages/go` version in `go.mod`, installed by the setup command below
- Tesseract language data for German and English when using `--ocr`

Install the native xberg library into the project-local, ignored `.xberg` directory:

```bash
go run ./cmd/setup
```

Run setup once on each machine before building or testing, and again after every xberg upgrade. It removes legacy machine-specific linker shims and vendors the native library for exactly the version `go.mod` selects, so a `go get -u` cannot leave a stale `libxberg_ffi.so` behind. The tracked `xberg_link.go` uses paths relative to the project, so builds do not contain another user's home-directory path.

Xberg distributes a shared native library. Keep the project-local `.xberg` directory in place when running the resulting binary, and rerun setup after moving the project or upgrading xberg.

## Build And Test

```bash
go run ./cmd/setup
CGO_ENABLED=1 go build -o markdownify .
CGO_ENABLED=1 go test ./...
CGO_ENABLED=1 go vet ./...
```

## Usage

```bash
./markdownify <input-file-or-directory> [--output <directory>] [--ocr] [--force] [--verbose|--mute]
```

The default output directory is `./out`. Directory inputs are traversed recursively and their hierarchy is mirrored under the output directory. Each source creates `<name>.md` and, when applicable, `<name>_files/image_N.<format>`.

`--ocr` uses xberg's scanned-page detection. Searchable PDF pages keep their native text layer; only pages that look scanned are sent to Tesseract. Extracted inline images are not OCRed separately, because OCRing every logo and numbering glyph is expensive and, without the language data installed, produces one failure per image. When the OCR backend itself is unavailable, for example because a language pack is neither installed nor downloadable, the document is re-extracted without OCR instead of being skipped.

## Output

Each run reports the document being converted and closes with the number of documents it converted. Documents that were left out — because the output is already up to date or because the format is unsupported — are counted but not reported, so that a re-run over a large tree does not bury the actual work in skip notices. `--verbose` adds those messages, `--mute` removes everything except warnings, and the two cannot be combined.

Progress output is colorized when the respective stream is an interactive terminal. Setting `NO_COLOR` to a non-empty value or `TERM=dumb` turns the colors off.

Non-fatal extractor warnings are reported per document on stderr. Warnings that differ only in the numbers they mention are folded into one line with an occurrence count.

## Markdown Post-Processing

xberg's Markdown needs a few document-agnostic clean-up passes, implemented in `postprocess.go`:

- **Running headers and footers.** xberg only removes page furniture that repeats verbatim inside a page margin, so a footer carrying a page number survives, and the PDF extractor often merges it into the last paragraph of a page. markdownify compares the first and the last line of every page, folds case and digits, and removes the longest word sequence that repeats on more than half of the pages. Detection is confined to those edge lines so that a repeating turn of phrase in the body text is not mistaken for furniture; only the outermost line of a multi-line header or footer is recognized.
- **Cover page headings.** Font-size clustering promotes every large glyph run on a title page to a heading, which invents headings the source document does not have. On a first page short enough to be a cover page, only the first heading is kept; the rest become emphasized paragraphs.
- **Uniform bold.** Some embedded font subsets advertise a bold weight for the whole document, which makes the extractor wrap every paragraph in `**`. When practically all body text is bold, the markers are dropped.
- **Bullet glyphs.** Word writes list bullets as glyphs of a symbol font, which map to the Unicode private use area and arrive as a paragraph of their own in front of the item text. Marker and text are folded back into one Markdown list item; nesting depth is not reconstructed, because the glyph does not carry it.

Note that `PdfConfig.TopMarginFraction` and `PdfConfig.BottomMarginFraction` are declared but unused in xberg v1.0.14, so they are no help against page furniture.

Image placeholders are mapped to the written files by the index xberg encodes in the placeholder target (`image_N.<format>`). Placeholders with an empty target, which some documents produce, are filled from the remaining images in document order. Nothing is appended to the document for images that no placeholder refers to.

