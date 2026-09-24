//go:build !darwin

package main

import (
	"fmt"
	"os"
)

// Outside macOS the OS starts a fresh process per link with the URL in
// argv, so there's nothing to keep running.
func runApp() {
	fmt.Fprint(os.Stderr, usage)
	os.Exit(2)
}
