package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const xbergModule = "github.com/xberg-io/xberg/packages/go"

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
		"-lib-dir", ".xberg/lib",
	)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "xberg setup failed: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Vendored xberg native library for %s %s\n", xbergModule, version)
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
