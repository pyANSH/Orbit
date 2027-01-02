// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows || !amd64

// Command orbit-shell is for 64-bit Windows alone. Elsewhere only what it decides without Windows (judge.go) is built, for its tests.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "orbit-shell: only on 64-bit Windows")
	os.Exit(1)
}
