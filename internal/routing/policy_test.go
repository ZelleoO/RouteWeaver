package routing

import (
	"net/netip"
	"testing"
)

func TestDecideIPPrecedence(t *testing.T) {
	p := Policy{
		BlockedPrefixes: []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")},
		PrivatePrefixes: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		ForceVPNPrefixes: []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16"), netip.MustParsePrefix("8.8.8.8/32")},
		ForceDirectPrefixes: []netip.Prefix{netip.MustParsePrefix("8.8.8.8/32")},
		GeoBlockedPrefixes: []netip.Prefix{netip.MustParsePrefix("9.9.9.0/24")},
	}
	tests := []struct{name, ip string; want Action; category Category}{
		{"blocked wins", "203.0.113.7", ActionBlock, CategoryBlocked},
		{"private wins over force vpn", "10.1.2.3", ActionDirect, CategoryPrivate},
		{"multicast is protected", "224.0.0.1", ActionDirect, CategoryPrivate},
		{"unspecified is protected", "0.0.0.0", ActionDirect, CategoryPrivate},
		{"force vpn wins over force direct", "8.8.8.8", ActionVPN, CategoryForceVPN},
		{"geoblock uses vpn", "9.9.9.4", ActionVPN, CategoryBlockedIPv4},
		{"unknown defaults direct", "1.1.1.1", ActionDirect, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := p.DecideIP(netip.MustParseAddr(tt.ip))
			if got.Action != tt.want || got.Category != tt.category {
				t.Fatalf("got (%s, %s), want (%s, %s)", got.Action, got.Category, tt.want, tt.category)
			}
		})
	}
}

func TestDecideIPPrivateBlockProfile(t *testing.T) {
	p := Policy{PrivateAction: ActionBlock}
	for _, ip := range []string{"0.1.2.3", "10.1.2.3", "127.0.0.1", "169.254.1.1", "224.0.0.1", "240.0.0.1", "::1", "fc00::1"} {
		got := p.DecideIP(netip.MustParseAddr(ip))
		if got.Action != ActionBlock || got.Category != CategoryPrivate {
			t.Errorf("%s: got %+v, want private BLOCK", ip, got)
		}
	}
}

func TestDecideDomainPrivateBlockProfile(t *testing.T) {
	p := Policy{PrivateAction: ActionBlock}
	for _, domain := range []string{"localhost", "router.local", "nas.lan", "printer"} {
		got, ok := p.DecideDomain(domain)
		if !ok || got.Action != ActionBlock || got.Category != CategoryPrivate {
			t.Errorf("%s: got %+v, matched=%v; want private BLOCK", domain, got, ok)
		}
	}
}

func TestDecideDomain(t *testing.T) {
	p := Policy{
		BlockedDomains: []string{"deny.example.net", "localhost"},
		ForceVPNDomains: []string{"vpn.example.net", "router.local"},
		ForceDirectDomains: []string{"direct.example.net"},
		GeoBlockedDomains: []string{"geo.example.net", "xn--e1afmkfd.xn--p1ai"},
	}
	tests := []struct {
		domain string
		want Action
		category Category
	}{
		{"deny.example.net", ActionBlock, CategoryBlocked},
		{"sub.deny.example.net", ActionBlock, CategoryBlocked},
		{"localhost", ActionBlock, CategoryBlocked},
		{"vpn.example.net", ActionVPN, CategoryForceVPN},
		{"sub.vpn.example.net", ActionVPN, CategoryForceVPN},
		{"direct.example.net", ActionDirect, CategoryForceDirect},
		{"geo.example.net", ActionVPN, CategoryBlockedDomain},
		{"sub.geo.example.net", ActionVPN, CategoryBlockedDomain},
		{"пример.рф", ActionVPN, CategoryBlockedDomain},
	}
	for _, tt := range tests {
		got, ok := p.DecideDomain(tt.domain)
		if !ok || got.Action != tt.want || got.Category != tt.category {
			t.Fatalf("%s: got %+v, matched=%v; want action=%s category=%s", tt.domain, got, ok, tt.want, tt.category)
		}
	}
	if got, ok := p.DecideDomain("unmatched.example.net"); !ok || got.Action != ActionDirect || got.Category != "" {
		t.Fatalf("unmatched domain should default DIRECT: %+v, matched=%v", got, ok)
	}
}

func TestDecideDomainPrivatePrecedenceAndMatcherParity(t *testing.T) {
	p := Policy{
		ForceVPNDomains: []string{"router.local", "host.internal", "printer"},
		ForceDirectDomains: []string{"nas.lan", "server"},
		GeoBlockedDomains: []string{"blocked.example.net"},
	}
	tests := []struct {
		name string
		domain string
	}{
		{"localhost exact", "localhost"},
		{"localhost subdomain", "api.localhost"},
		{"local suffix", "printer.local"},
		{"lan suffix", "nas.lan"},
		{"home arpa", "gateway.home.arpa"},
		{"internal suffix", "host.internal"},
		{"reserved example suffix", "service.example"},
		{"dotless hostname", "printer"},
		{"single letter hostname", "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := p.DecideDomain(tt.domain)
			if !ok || got.Action != ActionDirect || got.Category != CategoryPrivate {
				t.Fatalf("private domain must win over user and geo rules: got %+v, matched=%v", got, ok)
			}
			if !IsPrivateDomain(tt.domain) {
				t.Fatalf("IsPrivateDomain(%q) disagrees with DecideDomain", tt.domain)
			}
		})
	}

	for _, domain := range []string{"notlocalhost.com", "notexample.com", "host.local.example.com", "bad_name", "192.0.2.1"} {
		if IsPrivateDomain(domain) {
			t.Errorf("%q must not match private-domain rules", domain)
		}
	}
}

func TestNormalizeDomain(t *testing.T) {
	got, err := NormalizeDomain(" WWW.Example.COM. ")
	if err != nil { t.Fatal(err) }
	if got != "www.example.com" { t.Fatalf("got %q", got) }
	if _, err := NormalizeDomain("https://example.com/path"); err == nil { t.Fatal("expected URL rejection") }
	if _, err := NormalizeDomain("192.0.2.1"); err == nil { t.Fatal("expected IP literal rejection") }
	idn, err := NormalizeDomain("пример.рф")
	if err != nil { t.Fatal(err) }
	if idn != "xn--e1afmkfd.xn--p1ai" { t.Fatalf("IDN normalized to %q", idn) }
	if _, err := NormalizeDomain("service_name.example"); err == nil { t.Fatal("expected underscore rejection") }
}
