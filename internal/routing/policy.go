package routing

import (
	"net/netip"
	"strings"
)

type Action string
const (
	ActionBlock Action = "block"
	ActionDirect Action = "direct"
	ActionVPN Action = "vpn"
)

type Category string
const (
	CategoryBlocked Category = "blocked"
	CategoryBlockedDomain Category = "blocked-domains"
	CategoryPrivate Category = "private"
	CategoryForceVPN Category = "force-vpn"
	CategoryForceDirect Category = "force-direct"
	CategoryBlockedIPv4 Category = "blocked-ipv4"
	CategoryBlockedIPv6 Category = "blocked-ipv6"
)

type Decision struct {
	Action Action
	Category Category
	Matched string
}

// Policy stores normalized domain suffixes and IP prefixes.
// Domain entries match the exact domain and all its subdomains.
type Policy struct {
	BlockedDomains []string
	GeoBlockedDomains []string
	BlockedPrefixes []netip.Prefix
	PrivatePrefixes []netip.Prefix
	ForceVPNDomains []string
	ForceVPNPrefixes []netip.Prefix
	ForceDirectDomains []string
	ForceDirectPrefixes []netip.Prefix
	GeoBlockedPrefixes []netip.Prefix
}

func (p Policy) DecideDomain(domain string) (Decision, bool) {
	name, err := NormalizeDomain(domain)
	if err != nil { return Decision{}, false }
	if matched, ok := matchDomain(p.BlockedDomains, name); ok {
		return Decision{Action: ActionBlock, Category: CategoryBlocked, Matched: matched}, true
	}
	if matched, ok := matchDomain(p.ForceVPNDomains, name); ok {
		return Decision{Action: ActionVPN, Category: CategoryForceVPN, Matched: matched}, true
	}
	if matched, ok := matchDomain(p.ForceDirectDomains, name); ok {
		return Decision{Action: ActionDirect, Category: CategoryForceDirect, Matched: matched}, true
	}
	if matched, ok := matchDomain(p.GeoBlockedDomains, name); ok {
		return Decision{Action: ActionVPN, Category: CategoryBlockedDomain, Matched: matched}, true
	}
	return Decision{}, false
}

func (p Policy) DecideIP(addr netip.Addr) Decision {
	addr = addr.Unmap()
	if prefix, ok := firstContaining(p.BlockedPrefixes, addr); ok {
		return Decision{Action: ActionBlock, Category: CategoryBlocked, Matched: prefix.String()}
	}
	if prefix, ok := firstContaining(p.PrivatePrefixes, addr); ok {
		return Decision{Action: ActionDirect, Category: CategoryPrivate, Matched: prefix.String()}
	}
	if prefix, ok := firstContaining(p.ForceVPNPrefixes, addr); ok {
		return Decision{Action: ActionVPN, Category: CategoryForceVPN, Matched: prefix.String()}
	}
	if prefix, ok := firstContaining(p.ForceDirectPrefixes, addr); ok {
		return Decision{Action: ActionDirect, Category: CategoryForceDirect, Matched: prefix.String()}
	}
	if prefix, ok := firstContaining(p.GeoBlockedPrefixes, addr); ok {
		category := CategoryBlockedIPv4
		if prefix.Addr().Is6() { category = CategoryBlockedIPv6 }
		return Decision{Action: ActionVPN, Category: category, Matched: prefix.String()}
	}
	return Decision{Action: ActionDirect}
}

func matchDomain(entries []string, name string) (string, bool) {
	for _, entry := range entries {
		normalized, err := NormalizeDomain(entry)
		if err != nil { continue }
		if name == normalized || strings.HasSuffix(name, "."+normalized) { return normalized, true }
	}
	return "", false
}

func firstContaining(prefixes []netip.Prefix, addr netip.Addr) (netip.Prefix, bool) {
	for _, prefix := range prefixes {
		if prefix.IsValid() && prefix.Contains(addr) { return prefix, true }
	}
	return netip.Prefix{}, false
}
