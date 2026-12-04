package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	xbergModule = "github.com/xberg-io/xberg/packages/go"
	libDir      = ".xberg/lib"
)

func main() {
	if err := os.Remove("xberg_cgo_link.go"); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "remove legacy xberg linker shim: %v\n", err)
		os.Exit(1)
	}

	// The native library must match the Go binding exactly: the binding's cgo
	// preamble calls FFI symbols that only exist in its own release. Deriving
	// the version from the build list instead of hardcoding it keeps `go get -u`
	// from silently leaving a stale libxberg_ffi.so behind, which surfaces as
	// "undefined reference to xberg_*" at link time.
	version, err := xbergVersion()
	if err != nil {
		fmt.Fprintf(os.Stderr, "determine %s version: %v\n", xbergModule, err)
		os.Exit(1)
	}

	command := exec.Command(
		"go", "run",
		xbergModule+"/cmd/setup@"+version,
		"-lib-dir", libDir,
	)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "xberg setup failed: %v\n", err)
		os.Exit(1)
	}

	if err := pruneStaticArchives(libDir); err != nil {
		fmt.Fprintf(os.Stderr, "prune static archives: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Vendored xberg native library for %s %s\n", xbergModule, version)
}

// pruneStaticArchives removes libxberg_ffi.a (and any other .a) from the
// vendored library tree. xberg's setup copies the static archive next to the
// shared library even when linking dynamically, and its Rust objects carry
// embedded LLVM bitcode. The go command walks every -L directory and rejects
// the whole build ("disallowed LTO section __LLVM,__bitcode in #cgo LDFLAGS")
// if any library file in there contains such a section, regardless of whether
// that file is actually linked.
func pruneStaticArchives(libDir string) error {
	return filepath.WalkDir(libDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".a" {
			return nil
		}
		return os.Remove(path)
	})
}

// xbergVersion reports the xberg binding version selected by the main module.
func xbergVersion() (string, error) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Version}}", xbergModule).Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return "", fmt.Errorf("go list -m: %s", strings.TrimSpace(string(exitErr.Stderr)))
		}
		return "", err
	}
	version := strings.TrimSpace(string(out))
	if version == "" {
		return "", fmt.Errorf("%s is not in the module build list", xbergModule)
	}
	return version, nil
}
