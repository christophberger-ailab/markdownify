# markdownify-go

Go rewrite of `../markdownify`. It recursively converts documents to Markdown through the xberg Go SDK while preserving the original output layout and CLI behavior.

## Rationale

The Rust version was quick to vibecode but when Cargo compiles the Rust project in a WSL VM, it maxes out all CPUs, all memory and swap for minutes, rendering the VM inaccessible. Go compiles in seconds without 

## Requirements

- Go 1.26 or newer
- CGO and a C compiler
- The xberg v1.0.14 native library, installed by the setup command below
- Tesseract language data for German and English when using `--ocr`

Install the native xberg library into the project-local, ignored `.xberg` directory:

```bash
go run ./cmd/setup
```

Run setup once on each machine before building or testing. It removes legacy machine-specific linker shims. The tracked `xberg_link.go` uses paths relative to the project, so builds do not contain another user's home-directory path.

Xberg v1.0.14 distributes a shared native library. Keep the project-local `.xberg` directory in place when running the resulting binary, and rerun setup after moving the project or upgrading xberg.

## Build And Test

```bash
go run ./cmd/setup
CGO_ENABLED=1 go build -o markdownify .
CGO_ENABLED=1 go test ./...
CGO_ENABLED=1 go vet ./...
```

## Usage

```bash
./markdownify <input-file-or-directory> [--output <directory>] [--ocr] [--force]
```

The default output directory is `./out`. Directory inputs are traversed recursively and their hierarchy is mirrored under the output directory. Each source creates `<name>.md` and, when applicable, `<name>_files/image_N.<format>`.

`--ocr` uses xberg's scanned-page detection. Searchable PDF pages keep their native text layer; only pages that look scanned are sent to Tesseract. Extracted inline images are not OCRed separately.
