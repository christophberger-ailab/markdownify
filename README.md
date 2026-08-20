# markdownify-go

Go rewrite of `../markdownify`. It recursively converts documents to Markdown through the xberg Go SDK while preserving the original output layout and CLI behavior.

## Requirements

- Go 1.26 or newer
- CGO and a C compiler
- The xberg v1.0.14 native library
- Tesseract on `PATH` when using `--ocr`

Install the native xberg library and generate its machine-local linker shim:

```bash
go run github.com/xberg-io/xberg/packages/go/cmd/setup@v1.0.14
```

The generated `xberg_cgo_link.go` is machine-specific and ignored by Git. Xberg v1.0.14's setup command generates an outdated version sentinel; if setup produces an undefined `RequireNativeSetup_1_0_13` error, change that generated reference to `RequireNativeSetup_1_0_14`.

Xberg v1.0.14 distributes a shared native library. The resulting Go binary therefore depends on the cached native library referenced by the generated linker's runtime path; rerun setup after moving to another machine or upgrading xberg.

## Build And Test

```bash
CGO_ENABLED=1 go build -o markdownify .
CGO_ENABLED=1 go test ./...
CGO_ENABLED=1 go vet ./...
```

## Usage

```bash
./markdownify <input-file-or-directory> [--output <directory>] [--ocr] [--force]
```

The default output directory is `./out`. Directory inputs are traversed recursively and their hierarchy is mirrored under the output directory. Each source creates `<name>.md` and, when applicable, `<name>_files/image_N.<format>`.
