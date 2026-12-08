package sources

import (
	"net/netip"
	"testing"
)

func TestValidateParsedCategory(t *testing.T) {
	tests := []struct {
		name     string
		category string
		parsed   ParsedList
		wantErr  bool
	}{
		{"domain category", "blocked-domains", ParsedList{Domains: []string{"example.org"}}, false},
		{"domain category rejects IP", "blocked-domains", ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}, true},
		{"IPv4 category", "blocked-ipv4", ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}, false},
		{"IPv4 rejects IPv6", "blocked-ipv4", ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8::/32")}}, true},
		{"IPv6 category", "blocked-ipv6", ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8::/32")}}, false},
		{"IPv6 rejects IPv4", "blocked-ipv6", ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}, true},
		{"manual category accepts mixed", "force-vpn", ParsedList{Domains: []string{"example.org"}, Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}, false},
		{"unknown category", "video-services", ParsedList{}, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateParsedCategory(test.category, test.parsed)
			if (err != nil) != test.wantErr {
				t.Fatalf("validateParsedCategory() error = %v, wantErr %t", err, test.wantErr)
			}
		})
	}
}
