package main

import (
	"fmt"
	"os"

	"github.com/ZelleoO/RouteWeaver/internal/updaterhelper"
)

func main() {
	if err := updaterhelper.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "routeweaver-update-helper:", err)
		os.Exit(1)
	}
}
