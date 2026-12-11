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

func main() {
	policy := config.PolicyFile{
		SchemaVersion: "1.0",
		Policy: config.PolicySettings{
			Name: "xray-smoke-test",
			Outbounds: config.Outbounds{Direct: "direct-out", VPN: "vpn-out", Block: "block-out"},
			DefaultAction: "direct",
		},
		Private: config.PrivateNetworks{
			IPv4: []string{"10.0.0.0/8"},
			IPv6: []string{"fc00::/7"},
		},
	}
	policy.DNS = &config.DNSPolicy{
		Route: "direct", Tag: "routeweaver-dns", QueryStrategy: "UseIPv4",
		Servers: []config.DNSServer{
			{Address: "127.0.0.1", Port: 5353, Domains: []string{"dns-udp.routeweaver.net"}, SkipFallback: true, QueryStrategy: "UseIPv4"},
			{Address: "tcp://127.0.0.1:5353", Domains: []string{"dns-tcp.routeweaver.net"}, SkipFallback: true, QueryStrategy: "UseIPv4"},
			{Address: "https://127.0.0.1:8443/dns-query", Domains: []string{"dns-doh.routeweaver.net"}, SkipFallback: true, QueryStrategy: "UseIPv4"},
		},
	}
	data := aggregate.Result{
		Domains: map[string][]string{
			"blocked": {"deny.routeweaver.net"},
			"force-vpn": {"vpn.routeweaver.net", "router.local", "deny.routeweaver.net"},
			"force-direct": {"direct.routeweaver.net", "vpn.routeweaver.net"},
			"blocked-domains": {"geo.routeweaver.net"},
		},
		Prefixes: map[string][]string{
			"blocked": {"198.51.100.0/24", "2001:db8:ffff::/48"},
			"force-vpn": {"203.0.113.0/24"},
			"force-direct": {"192.0.2.0/24"},
			"blocked-ipv4": {"100.64.0.0/10"},
			"blocked-ipv6": {"2001:db8::/32"},
		},
		CanPublish: true,
	}
	assets, err := geodata.EncodeWithPrivate(data, []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fc00::/7")})
	if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	assetDir := os.Getenv("ROUTEWEAVER_XRAY_ASSET_DIR")
	if assetDir == "" { fmt.Fprintln(os.Stderr, "ROUTEWEAVER_XRAY_ASSET_DIR is required"); os.Exit(1) }
	if err := os.MkdirAll(assetDir, 0o755); err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	geoSiteAlias := geodata.ResourceAlias(assets.GeoSite)
	geoIPAlias := geodata.ResourceAlias(assets.GeoIP)
	geoSiteName, err := geodata.ResourceFileName("geosite", geoSiteAlias)
	if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	geoIPName, err := geodata.ResourceFileName("geoip", geoIPAlias)
	if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	if err := os.WriteFile(filepath.Join(assetDir, geoSiteName), assets.GeoSite, 0o644); err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	if err := os.WriteFile(filepath.Join(assetDir, geoIPName), assets.GeoIP, 0o644); err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	fragment, err := xray.GenerateRoutingWithAliases(policy, data, geoSiteAlias, geoIPAlias)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var routingFragment struct {
		Routing map[string]any `json:"routing"`
		DNS map[string]any `json:"dns"`
	}
	if err := json.Unmarshal(fragment, &routingFragment); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if routingFragment.DNS == nil {
		fmt.Fprintln(os.Stderr, "generated DNS policy is missing")
		os.Exit(1)
	}
	routingFragment.DNS["hosts"] = map[string]string{
		"direct.routeweaver.net": "100.64.1.1",
		"geo.routeweaver.net": "100.64.1.1",
		"unmatched.routeweaver.net": "1.1.1.1",
	}

	routingJSON, err := json.Marshal(routingFragment.Routing)
	if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	config := struct {
		Log struct {
			LogLevel string `json:"loglevel"`
		} `json:"log"`
		Inbounds []map[string]any `json:"inbounds"`
		DNS map[string]any `json:"dns"`
		Outbounds []map[string]any `json:"outbounds"`
		Routing json.RawMessage `json:"routing"`
	}{
		Inbounds: []map[string]any{
			{"tag": "smoke-in", "listen": "127.0.0.1", "port": 10808, "protocol": "socks", "settings": map[string]any{"auth": "noauth", "udp": true}},
			{"tag": "sniff-in", "listen": "127.0.0.1", "port": 10809, "protocol": "dokodemo-door", "settings": map[string]any{"network": "tcp", "address": "1.1.1.1", "port": 443}, "sniffing": map[string]any{"enabled": true, "destOverride": []string{"tls", "http"}, "routeOnly": true}},
		},
		DNS: routingFragment.DNS,
		Outbounds: []map[string]any{
			{"tag": "direct-out", "protocol": "freedom", "settings": map[string]any{}},
			{"tag": "vpn-out", "protocol": "socks", "settings": map[string]any{"servers": []map[string]any{{"address": "127.0.0.1", "port": 1}}}},
			{"tag": "block-out", "protocol": "blackhole", "settings": map[string]any{}},
		},
		Routing: routingJSON,
	}
	config.Log.LogLevel = "debug"
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(config); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
