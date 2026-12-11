//go:build windows

// Package main builds a deliberately protocol-v1-only helper image for the
// Windows updater compatibility tests. It must never be used in a release.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println("RouteWeaver update helper legacy")
		return
	}
	fmt.Fprintln(os.Stderr, "legacy helper does not implement transaction protocol v2")
	os.Exit(2)
}
