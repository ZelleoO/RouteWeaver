package routing

import (
	"os"
	"net/netip"
	"path/filepath"
	"testing"
)

func TestLoadOverridesAndPrecedence(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "config", "overrides")
	if err := os.MkdirAll(dir, 0755); err != nil { t.Fatal(err) }
	files := map[string]string{
		"blocked.txt": "deny.example.net\n203.0.113.8\n",
		"blocked-domains.txt": "geo.example.net\n",
		"blocked-ipv4.txt": "9.9.9.0/24\n",
		"blocked-ipv6.txt": "2606:4700::/32\n",
		"force-vpn.txt": "vpn.example.net\n8.8.8.8\n",
		"force-direct.txt": "direct.example.net\n8.8.8.8\n",
	}
	for name, value := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil { t.Fatal(err) }
	}
	p, err := LoadOverrides(root)
	if err != nil { t.Fatal(err) }

	if got, _ := p.DecideDomain("sub.deny.example.net"); got.Action != ActionBlock { t.Fatalf("deny domain: %+v", got) }
	if got, _ := p.DecideDomain("geo.example.net"); got.Action != ActionVPN || got.Category != CategoryBlockedDomain { t.Fatalf("geo domain: %+v", got) }
	if got, _ := p.DecideDomain("vpn.example.net"); got.Action != ActionVPN { t.Fatalf("force vpn: %+v", got) }
	if got, _ := p.DecideDomain("direct.example.net"); got.Action != ActionDirect { t.Fatalf("force direct: %+v", got) }

	if got := p.DecideIP(mustAddr(t, "203.0.113.8")); got.Action != ActionBlock { t.Fatalf("deny IP: %+v", got) }
	if got := p.DecideIP(mustAddr(t, "10.10.1.1")); got.Action != ActionDirect || got.Category != CategoryPrivate { t.Fatalf("private IP: %+v", got) }
	if got := p.DecideIP(mustAddr(t, "8.8.8.8")); got.Action != ActionVPN { t.Fatalf("force vpn must beat force direct: %+v", got) }
	if got := p.DecideIP(mustAddr(t, "9.9.9.99")); got.Action != ActionVPN { t.Fatalf("geographic IP: %+v", got) }
	if got := p.DecideIP(mustAddr(t, "2606:4700::1")); got.Action != ActionVPN || got.Category != CategoryBlockedIPv6 { t.Fatalf("geographic IPv6: %+v", got) }
}

func TestLoadOverridesFailsOnMissingList(t *testing.T) {
	root := t.TempDir()
	if _, err := LoadOverrides(root); err == nil { t.Fatal("expected missing-list error") }
}

func mustAddr(t *testing.T, value string) netip.Addr {
	t.Helper()
	addr, err := netip.ParseAddr(value)
	if err != nil { t.Fatal(err) }
	return addr
}

func TestLoadOverridesIncludesSystemProtectedRanges(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "config", "overrides")
	if err := os.MkdirAll(dir, 0755); err != nil { t.Fatal(err) }
	for _, name := range []string{"blocked.txt", "blocked-domains.txt", "blocked-ipv4.txt", "blocked-ipv6.txt", "force-vpn.txt", "force-direct.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil { t.Fatal(err) }
	}
	p, err := LoadOverrides(root)
	if err != nil { t.Fatal(err) }
	for _, ip := range []string{"0.0.0.0", "224.0.0.1", "255.255.255.255", "::", "ff02::1"} {
		got := p.DecideIP(mustAddr(t, ip))
		if got.Action != ActionDirect || got.Category != CategoryPrivate {
			t.Errorf("%s must be protected DIRECT, got %+v", ip, got)
		}
	}
}
