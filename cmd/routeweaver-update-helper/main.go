package main

import (
	"fmt"
	"os"

	"github.com/ZelleoO/RouteWeaver/internal/updaterhelper"
)

func main() {
	var err error
	if len(os.Args) > 1 && os.Args[1] == "rollback" {
		err = updaterhelper.RunRollback(os.Args[2:])
	} else {
		err = updaterhelper.Run(os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "routeweaver-update-helper:", err)
		os.Exit(1)
	}
}
