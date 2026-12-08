package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ZelleoO/RouteWeaver/internal/routing"
)

const version = "0.1.0-dev"

func main() {
	if len(os.Args) < 2 { usage(); os.Exit(2) }
	switch os.Args[1] {
	case "version":
		fmt.Printf("RouteWeaver %s\n", version)
	case "validate-lists":
		if err := validateLists("."); err != nil {
			fmt.Fprintln(os.Stderr, "validation failed:", err)
			os.Exit(1)
		}
		fmt.Println("All local override lists are valid.")
	default:
		usage()
		os.Exit(2)
	}
}

func validateLists(root string) error {
	for _, name := range []string{"blocked-domains.txt"} {
		if err := validateFile(filepath.Join(root, "config", "overrides", name), "domain"); err != nil { return err }
	}
	for _, name := range []string{"blocked-ipv4.txt", "blocked-ipv6.txt"} {
		kind := "ipv4"
		if name == "blocked-ipv6.txt" { kind = "ipv6" }
		if err := validateFile(filepath.Join(root, "config", "overrides", name), kind); err != nil { return err }
	}
	for _, name := range []string{"force-vpn.txt", "force-direct.txt", "blocked.txt"} {
		if err := validateFile(filepath.Join(root, "config", "overrides", name), "mixed"); err != nil { return err }
	}
	return nil
}

func validateFile(path, kind string) error {
	f, err := os.Open(path)
	if err != nil { return fmt.Errorf("%s: %w", path, err) }
	defer f.Close()
	entries, err := routing.ReadEntries(f)
	if err != nil { return fmt.Errorf("%s: %w", path, err) }
	for i, entry := range entries {
		if kind == "domain" {
			if _, err := routing.NormalizeDomain(entry); err != nil { return fmt.Errorf("%s: entry %d: %w", path, i+1, err) }
			continue
		}
		if kind == "ipv4" || kind == "ipv6" {
			prefix, err := routing.NormalizePrefix(entry)
			if err != nil { return fmt.Errorf("%s: entry %d: %w", path, i+1, err) }
			if kind == "ipv4" && !prefix.Addr().Is4() { return fmt.Errorf("%s: entry %d is not IPv4", path, i+1) }
			if kind == "ipv6" && !prefix.Addr().Is6() { return fmt.Errorf("%s: entry %d is not IPv6", path, i+1) }
			continue
		}
		if _, err := routing.NormalizeDomain(entry); err == nil { continue }
		if _, err := routing.NormalizePrefix(entry); err == nil { continue }
		return fmt.Errorf("%s: entry %d is neither a valid domain nor IP/CIDR: %q", path, i+1, entry)
	}
	return nil
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: routeweaver <version|validate-lists>")
}
