package main

import (
	"context"\n\t"encoding/json"
	"fmt"
	"net/netip"
	"os"

	"github.com/ZelleoO/RouteWeaver/internal/config"
	"github.com/ZelleoO/RouteWeaver/internal/routing"\n\t"github.com/ZelleoO/RouteWeaver/internal/sources"
)

const version = "0.4.0-dev"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version":
		fmt.Printf("RouteWeaver %s\n", version)
	case "validate-config":
		path := "config/policy.example.yaml"
		if len(os.Args) == 3 {
			path = os.Args[2]
		} else if len(os.Args) > 3 {
			usage()
			os.Exit(2)
		}
		if _, err := config.LoadPolicyFile(path); err != nil {
			fail(err)
		}
		fmt.Printf("OK: policy configuration %s is valid.\n", path)
	case "validate-sources":
		path := "config/sources.example.yaml"
		if len(os.Args) == 3 {
			path = os.Args[2]
		} else if len(os.Args) > 3 {
			usage()
			os.Exit(2)
		}
		if _, err := config.LoadSourceFile(path); err != nil {
			fail(err)
		}
		fmt.Printf("OK: source registry %s is valid.\n", path)
	case "validate-lists":
		policy, _, err := routing.LoadPolicy(".", "config/policy.example.yaml")
		if err != nil {
			fail(err)
		}
		fmt.Printf("OK: override lists loaded and validated. Private prefixes: %d.\n", len(policy.PrivatePrefixes))
	case "explain":
		if len(os.Args) != 4 {
			usage()
			os.Exit(2)
		}
		policy, _, err := routing.LoadPolicy(".", "config/policy.example.yaml")
		if err != nil {
			fail(err)
		}
		var decision routing.Decision
		switch os.Args[2] {
		case "domain":
			var matched bool
			decision, matched = policy.DecideDomain(os.Args[3])
			if !matched {
				fail(fmt.Errorf("invalid domain: %q", os.Args[3]))
			}
		case "ip":
			addr, err := netip.ParseAddr(os.Args[3])
			if err != nil {
				fail(fmt.Errorf("invalid IP address %q: %w", os.Args[3], err))
			}
			decision = policy.DecideIP(addr)
		default:
			usage()
			os.Exit(2)
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(decision); err != nil {
			fail(err)
		}
	default:
		usage()
		os.Exit(2)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage:")
	fmt.Fprintln(os.Stderr, "  routeweaver version")
	fmt.Fprintln(os.Stderr, "  routeweaver validate-config [path]")
	fmt.Fprintln(os.Stderr, "  routeweaver validate-sources [path]")\n\tfmt.Fprintln(os.Stderr, "  routeweaver fetch-source <source-id> [sources.yaml] [data-root]")
	fmt.Fprintln(os.Stderr, "  routeweaver validate-lists")
	fmt.Fprintln(os.Stderr, "  routeweaver explain domain <name>")
	fmt.Fprintln(os.Stderr, "  routeweaver explain ip <address>")
}
