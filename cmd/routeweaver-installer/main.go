package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"

	"github.com/ZelleoO/RouteWeaver/internal/installer"
)

func main() {
	if len(os.Args) != 2 || os.Args[1] != "check" {
		fmt.Fprintln(os.Stderr, "Usage: routeweaver-installer check")
		os.Exit(2)
	}
	report, err := installer.InspectHost("/", runtime.GOOS, runtime.GOARCH,
		installer.SystemdRuntimeActive("/proc", "/run"), exec.LookPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Host inspection failed:", err)
		os.Exit(1)
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		fmt.Fprintln(os.Stderr, "Could not encode host report")
		os.Exit(1)
	}
	if !report.Supported {
		os.Exit(1)
	}
}
