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
	data := aggregate.Result{
		Domains: map[string][]string{
			"blocked": {"deny.example"},
			"force-vpn": {"vpn.example"},
			"force-direct": {"direct.example"},
			"blocked-domains": {"geo.example"},
		},
		Prefixes: map[string][]string{
			"blocked": {"198.51.100.0/24"},
			"force-vpn": {"203.0.113.0/24"},
			"force-direct": {"192.0.2.0/24"},
			"blocked-ipv4": {"100.64.0.0/10"},
			"private": {"10.0.0.0/8"},
			"blocked-ipv6": {"2001:db8::/32"},
		},
		CanPublish: true,
	}
	assets, err := geodata.EncodeWithPrivate(data, []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fc00::/7")})
	if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	assetDir := os.Getenv("ROUTEWEAVER_XRAY_ASSET_DIR")
	if assetDir == "" { fmt.Fprintln(os.Stderr, "ROUTEWEAVER_XRAY_ASSET_DIR is required"); os.Exit(1) }
	if err := os.MkdirAll(assetDir, 0o755); err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	if err := os.WriteFile(filepath.Join(assetDir, "geosite.dat"), assets.GeoSite, 0o644); err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	if err := os.WriteFile(filepath.Join(assetDir, "geoip.dat"), assets.GeoIP, 0o644); err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	fragment, err := xray.GenerateRouting(policy, data)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var routingFragment struct {
		Routing map[string]any `json:"routing"`
	}
	if err := json.Unmarshal(fragment, &routingFragment); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	rules, ok := routingFragment.Routing["rules"].([]any)
	if !ok { fmt.Fprintln(os.Stderr, "generated routing rules have unexpected type"); os.Exit(1) }
	rules = append(rules,
		map[string]any{"type":"field","domain":[]string{"geosite:ROUTEWEAVER_BLOCKED_DOMAINS"},"outboundTag":"vpn-out"},
		map[string]any{"type":"field","ip":[]string{"geoip:ROUTEWEAVER_BLOCKED_IPV4"},"outboundTag":"vpn-out"},
		map[string]any{"type":"field","ip":[]string{"geoip:ROUTEWEAVER_PRIVATE"},"outboundTag":"direct-out"},
	)
	routingFragment.Routing["rules"] = rules
	routingJSON, err := json.Marshal(routingFragment.Routing)
	if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	config := struct {
		Log struct {
			LogLevel string `json:"loglevel"`
		} `json:"log"`
		Inbounds []map[string]any `json:"inbounds"`
		Outbounds []map[string]any `json:"outbounds"`
		Routing json.RawMessage `json:"routing"`
	}{
		Inbounds: []map[string]any{
			{"tag": "smoke-in", "listen": "127.0.0.1", "port": 10808, "protocol": "socks", "settings": map[string]any{"auth": "noauth", "udp": true}},
		},
		Outbounds: []map[string]any{
			{"tag": "direct-out", "protocol": "freedom", "settings": map[string]any{}},
			{"tag": "vpn-out", "protocol": "blackhole", "settings": map[string]any{}},
			{"tag": "block-out", "protocol": "blackhole", "settings": map[string]any{}},
		},
		Routing: routingJSON,
	}
	config.Log.LogLevel = "warning"
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(config); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
