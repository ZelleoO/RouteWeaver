package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/installer"
	"github.com/ZelleoO/RouteWeaver/internal/updater"
)

var version = "dev"\n\nvar version = "dev"

const defaultInstallPath = "/usr/local/bin/routeweaver"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version":
		if len(os.Args) != 2 {
			usage()
			os.Exit(2)
		}
		fmt.Printf("RouteWeaver installer %s\n", version)
	case "check":
		if len(os.Args) != 2 {
			usage()
			os.Exit(2)
		}
		report, err := inspectHost()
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
	case "bootstrap":
		if len(os.Args) > 3 {
			usage()
			os.Exit(2)
		}
		if runtime.GOOS != "linux" {
			fatal("first-install bootstrap currently supports Linux only")
		}
		if os.Geteuid() != 0 {
			fatal("bootstrap must run as root; use sudo")
		}
		destination := defaultInstallPath
		if len(os.Args) == 3 {
			destination = os.Args[2]
		}
		if destination == "" || destination[0] != '/' {
			fatal("installation destination must be an absolute path")
		}
		report, err := inspectHost()
		if err != nil {
			fatal("host inspection failed: " + err.Error())
		}
		if !report.Supported {
			encoded, _ := json.MarshalIndent(report, "", "  ")
			fatal("host is not supported; no files were installed:\n" + string(encoded))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		version, err := updater.Bootstrap(ctx, "ZelleoO/RouteWeaver", destination, runtime.GOOS, runtime.GOARCH, nil)
		if err != nil {
			fatal(err.Error())
		}
		fmt.Printf("RouteWeaver %s installed at %s\n", version, destination)
		fmt.Println("Only the RouteWeaver CLI was installed. 3x-ui, Xray, VPN, DNS, firewall and system services were not changed.")
	default:
		usage()
		os.Exit(2)
	}
}

func inspectHost() (installer.PreflightReport, error) {
	return installer.InspectHost("/", runtime.GOOS, runtime.GOARCH,
		installer.SystemdRuntimeActive("/proc", "/run"), exec.LookPath)
}

func fatal(message string) {
	fmt.Fprintln(os.Stderr, "routeweaver-installer:", message)
	os.Exit(1)
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: routeweaver-installer version | check | bootstrap [absolute-destination]")
}
