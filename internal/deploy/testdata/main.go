package main

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
	"github.com/ZelleoO/RouteWeaver/internal/config"
	"github.com/ZelleoO/RouteWeaver/internal/geodata"
	"github.com/ZelleoO/RouteWeaver/internal/xray"
)

// This fixture creates a complete, real GeoData release and a clean Xray
// config so CI exercises the same prepare-xray path used by administrators.
func main() {
	if len(os.Args) < 3 || len(os.Args) > 4 {
		fail("usage: testdata <data-root> <xray-config-path> [both|ip-only|domain-only]")
	}
	root, configPath := os.Args[1], os.Args[2]
	mode := "both"
	if len(os.Args) == 4 {
		mode = os.Args[3]
	}
	policy := config.PolicyFile{
		SchemaVersion: "1.0",
		Policy: config.PolicySettings{
			Name: "prepare-xray-integration",
			Outbounds: config.Outbounds{Direct: "direct-out", VPN: "vpn-out", Block: "block-out"},
			DefaultAction: "direct",
		},
	}
	if os.Getenv("ROUTEWEAVER_TEST_DISABLE_DNS") != "1" {
		policy.DNS = &config.DNSPolicy{
			Route: "vpn", Tag: "routeweaver-dns", QueryStrategy: "UseIP",
			Servers: []config.DNSServer{{Address: "https://1.1.1.1/dns-query", TimeoutMS: 4000}},
		}
	}
	result := aggregate.Result{
		Domains: map[string][]string{},
		Prefixes: map[string][]string{},
		CanPublish: true,
	}
	var private []netip.Prefix
	switch mode {
	case "both":
		policy.Private = config.PrivateNetworks{IPv4: []string{"10.0.0.0/8"}, IPv6: []string{"fc00::/7"}}
		result.Domains = map[string][]string{
			"blocked": {"deny.example.net"},
			"force-vpn": {"deny.example.net", "vpn.example.net"},
			"force-direct": {"deny.example.net", "vpn.example.net", "direct.example.net"},
			"blocked-domains": {"deny.example.net", "vpn.example.net", "direct.example.net", "geo.example.net"},
		}
		result.Prefixes = map[string][]string{
			"blocked": {"198.51.100.0/24", "10.42.0.0/16"},
			"force-vpn": {"198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32", "fc00::/7"},
			"force-direct": {"203.0.113.0/24", "192.0.2.0/24"},
			"blocked-ipv4": {"100.64.0.0/10", "192.0.2.0/24"},
			"blocked-ipv6": {"2001:db8::/32", "fc00::/7"},
		}
		private = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fc00::/7")}
	case "ip-only":
		policy.Private = config.PrivateNetworks{IPv4: []string{"10.0.0.0/8"}, IPv6: []string{"fc00::/7"}}
		result.Prefixes = map[string][]string{
			"blocked-ipv4": {"100.64.0.0/10"},
			"blocked-ipv6": {"2001:db8::/32"},
		}
		private = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fc00::/7")}
	case "domain-only":
		result.Domains = map[string][]string{"blocked-domains": {"geo.example.net"}}
	default:
		fail("mode must be both, ip-only or domain-only")
	}
	var assets geodata.Artifacts
	if mode == "domain-only" {
		// Deliberately omit all GeoIP artifacts: private IP protection must be
		// encoded inline in the Xray routing rule, not depend on GeoIP sources.
		assets, err = geodata.Encode(result)
	} else {
		assets, err = geodata.EncodeWithPrivate(result, private)
	}
	if err != nil { fail(err.Error()) }
	routing, err := xray.GenerateRouting(policy, result)
	if err != nil { fail(err.Error()) }
	if _, err := aggregate.WriteArtifactsWithAssets(root, result, routing, assets.GeoSite, assets.GeoIP); err != nil {
		fail(err.Error())
	}
	full := map[string]any{
		"log": map[string]any{"loglevel": "warning"},
		"inbounds": []map[string]any{
			{"tag": "integration-in", "listen": "127.0.0.1", "port": 10808, "protocol": "socks", "settings": map[string]any{"auth": "noauth", "udp": true}},
		},
		"outbounds": []map[string]any{
			{"tag": "direct-out", "protocol": "freedom", "settings": map[string]any{}},
			{"tag": "vpn-out", "protocol": "blackhole", "settings": map[string]any{}},
			{"tag": "block-out", "protocol": "blackhole", "settings": map[string]any{}},
		},
	}
	data, err := json.MarshalIndent(full, "", "  ")
	if err != nil { fail(err.Error()) }
	if err := os.MkdirAll(filepath.Dir(configPath), 0o750); err != nil { fail(err.Error()) }
	if err := os.WriteFile(configPath, append(data, '\n'), 0o640); err != nil { fail(err.Error()) }
	fmt.Println("Created real GeoData release and clean Xray config for integration test.")
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
