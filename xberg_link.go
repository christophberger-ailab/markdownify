package main

/*
#cgo linux,amd64 LDFLAGS: -L${SRCDIR}/.xberg/lib/linux-x86_64 -Wl,-rpath,${SRCDIR}/.xberg/lib/linux-x86_64
#cgo linux,arm64 LDFLAGS: -L${SRCDIR}/.xberg/lib/linux-aarch64 -Wl,-rpath,${SRCDIR}/.xberg/lib/linux-aarch64
#cgo darwin,amd64 LDFLAGS: -L${SRCDIR}/.xberg/lib/macos-x86_64 -Wl,-rpath,${SRCDIR}/.xberg/lib/macos-x86_64
#cgo darwin,arm64 LDFLAGS: -L${SRCDIR}/.xberg/lib/macos-arm64 -Wl,-rpath,${SRCDIR}/.xberg/lib/macos-arm64
#cgo windows,amd64 LDFLAGS: -L${SRCDIR}/.xberg/lib/windows-x86_64
*/
import "C"

import xbergnativesetup "github.com/xberg-io/xberg/packages/go"

var _ = xbergnativesetup.RequireNativeSetup_1_0_14
