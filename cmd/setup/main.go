package main

import (
	"fmt"
	"os"
	"os/exec"
)

func main() {
	if err := os.Remove("xberg_cgo_link.go"); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "remove legacy xberg linker shim: %v\n", err)
		os.Exit(1)
	}

	command := exec.Command(
		"go", "run",
		"github.com/xberg-io/xberg/packages/go/cmd/setup@v1.0.14",
		"-lib-dir", ".xberg/lib",
	)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "xberg setup failed: %v\n", err)
		os.Exit(1)
	}
}
