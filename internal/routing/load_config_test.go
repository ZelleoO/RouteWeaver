package routing

import (
	"testing"
	"os"
	"path/filepath"

	"github.com/ZelleoO/RouteWeaver/internal/config"
)

func TestParseConfiguredPrivate(t *testing.T) {
	got, err := parseConfiguredPrivate(config.PrivateNetworks{
		IPv4: []string{"10.0.0.0/8"},
		IPv6: []string{"fc00::/7"},
	})
	if err != nil { t.Fatal(err) }
	if len(got) != 2 { t.Fatalf("got %d prefixes, want 2", len(got)) }
}

func TestParseConfiguredPrivateRejectsInvalidPrefix(t *testing.T) {
	_, err := parseConfiguredPrivate(config.PrivateNetworks{IPv4: []string{"not-a-cidr"}})
	if err == nil { t.Fatal("expected invalid CIDR error") }
}

func TestLoadPolicyRetainsBuiltinSpecialUseNetworks(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "config", "overrides")
	if err := os.MkdirAll(dir, 0755); err != nil { t.Fatal(err) }
	for _, name := range []string{"blocked.txt", "blocked-domains.txt", "blocked-ipv4.txt", "blocked-ipv6.txt", "force-vpn.txt", "force-direct.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil { t.Fatal(err) }
	}
	policy, _, err := LoadPolicy(root, "../../config/policy.example.yaml")
	if err != nil { t.Fatal(err) }
	for _, ip := range []string{"100.64.0.1", "192.0.2.1", "198.18.0.1", "2001:db8::1", "ff02::1"} {
		got := policy.DecideIP(mustAddr(t, ip))
		if got.Action != ActionDirect || got.Category != CategoryPrivate {
			t.Errorf("%s must remain system-protected DIRECT, got %+v", ip, got)
		}
	}
}
