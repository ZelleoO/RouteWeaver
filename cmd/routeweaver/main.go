package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
	"github.com/ZelleoO/RouteWeaver/internal/config"
	"github.com/ZelleoO/RouteWeaver/internal/routing"
	"github.com/ZelleoO/RouteWeaver/internal/sources"
	"github.com/ZelleoO/RouteWeaver/internal/xray"
)

const version = "0.5.0-dev"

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
	case "fetch-source":
		if len(os.Args) < 3 || len(os.Args) > 5 {
			usage()
			os.Exit(2)
		}
		sourcesPath := "config/sources.example.yaml"
		root := "."
		if len(os.Args) >= 4 {
			sourcesPath = os.Args[3]
		}
		if len(os.Args) == 5 {
			root = os.Args[4]
		}
		registry, err := config.LoadSourceFile(sourcesPath)
		if err != nil {
			fail(err)
		}
		var selected *config.Source
		for i := range registry.Sources {
			if registry.Sources[i].ID == os.Args[2] {
				selected = &registry.Sources[i]
				break
			}
		}
		if selected == nil {
			fail(fmt.Errorf("source %q was not found", os.Args[2]))
		}
		result, err := sources.IngestWithFallback(context.Background(), root, *selected, registry.Settings)
		if err != nil {
			fail(err)
		}
		if result.UsedPrevious {
			fmt.Printf("WARNING: source %s failed; previous successful data is being reused. Error: %s\n", selected.ID, result.LastError)
		} else {
			fmt.Printf("OK: source %s fetched and parsed. Entries: %d; unique: %d; duplicates: %d\nRaw snapshot: %s\n",
				selected.ID, result.Stats.InputEntries, result.Stats.UniqueEntries, result.Stats.Duplicates, result.Snapshot.DataPath)
		}
	case "build":
		if len(os.Args) > 5 {
			usage()
			os.Exit(2)
		}
		sourcesPath := "config/sources.example.yaml"
		root := "."
		policyPath := "config/policy.example.yaml"
		if len(os.Args) >= 3 {
			sourcesPath = os.Args[2]
		}
		if len(os.Args) >= 4 {
			root = os.Args[3]
		}
		if len(os.Args) == 5 {
			policyPath = os.Args[4]
		}
		policyConfig, err := config.LoadPolicyFile(policyPath)
		if err != nil {
			fail(err)
		}
		registry, err := config.LoadSourceFile(sourcesPath)
		if err != nil {
			fail(err)
		}
		var inputs []aggregate.SourceData
		for _, source := range registry.Sources {
			if !source.Enabled {
				continue
			}
			state, err := sources.LoadSourceState(root, source.ID)
			if err != nil {
				fail(fmt.Errorf("source %q has no usable successful state: %w; run fetch-source first", source.ID, err))
			}
			if state.Category != source.Category || state.Format != source.Format {
				fail(fmt.Errorf("source %q cached state does not match configured category/format; fetch it again", source.ID))
			}
			inputs = append(inputs, aggregate.SourceData{
				SourceID: source.ID, Category: source.Category, Format: state.Format,
				URL: source.URL, UpdatedAt: state.UpdatedAt.UTC().Format(time.RFC3339),
				RawSHA256: state.RawSHA256, LicenseName: source.License.Name,
				LicenseURL: source.License.URL, Attribution: source.License.Attribution, AttributionRequired: source.License.AttributionRequired,
				RedistributionAllowed: source.License.RedistributionAllowed, Parsed: state.Parsed,
			})
		}
		overridePolicy, err := routing.LoadOverrides(".")
		if err != nil {
			fail(fmt.Errorf("load manual overrides: %w", err))
		}
		inputs = append(inputs, aggregate.FromManualOverrides(overridePolicy)...)
		for _, prefix := range overridePolicy.PrivatePrefixes {
			if prefix.Addr().Is4() {
				policyConfig.Private.IPv4 = append(policyConfig.Private.IPv4, prefix.String())
			} else if prefix.Addr().Is6() {
				policyConfig.Private.IPv6 = append(policyConfig.Private.IPv6, prefix.String())
			}
		}
		if len(inputs) == 0 {
			fail(fmt.Errorf("no enabled sources or manual overrides are configured"))
		}
		result, err := aggregate.Build(inputs)
		if err != nil {
			fail(err)
		}
		routingJSON, err := xray.GenerateRouting(policyConfig, result)
		if err != nil {
			fail(err)
		}
		written, err := aggregate.WriteArtifactsWithXray(root, result, routingJSON)
		if err != nil {
			fail(fmt.Errorf("%w; conflict report: %s", err, written.ReportPath))
		}
		fmt.Printf("OK: aggregate built from %d enabled sources.\nAggregation: %s\nXray routing: %s\nManifest: %s\n",
			len(inputs), written.AggregationPath, written.XrayRoutingPath, written.ManifestPath)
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
	fmt.Fprintln(os.Stderr, "  routeweaver validate-sources [path]")
	fmt.Fprintln(os.Stderr, "  routeweaver fetch-source <source-id> [sources.yaml] [data-root]")
	fmt.Fprintln(os.Stderr, "  routeweaver build [sources.yaml] [data-root] [policy.yaml]")
	fmt.Fprintln(os.Stderr, "  routeweaver validate-lists")
	fmt.Fprintln(os.Stderr, "  routeweaver explain domain <name>")
	fmt.Fprintln(os.Stderr, "  routeweaver explain ip <address>")
}
