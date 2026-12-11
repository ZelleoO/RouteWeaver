package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/updater"
)

// This acceptance-only executable exercises the production updater against an
// explicitly selected, provenance-verified prerelease. It is not shipped.
func main() {
	if runtime.GOOS != "windows" {
		fmt.Fprintln(os.Stderr, "published updater acceptance is Windows-only")
		os.Exit(2)
	}
	if len(os.Args) != 5 {
		fmt.Fprintln(os.Stderr, "usage: routeweaver-updater-acceptance <owner/repo> <target-tag> <current-version> <installed-routeweaver.exe>")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	err := updater.InstallRelease(ctx, os.Args[1], os.Args[2], os.Args[3], os.Args[4], runtime.GOOS, runtime.GOARCH, nil)
	if !errors.Is(err, updater.ErrUpdateScheduled) {
		if err == nil {
			fmt.Fprintln(os.Stderr, "Windows updater returned without scheduling the paired transaction")
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
	fmt.Printf("Windows update transaction scheduled: %s -> %s\n", os.Args[3], os.Args[2])
}
