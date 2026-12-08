package routing

import (
	"net/netip"
	"strings"
)

type Action string

const (
	ActionBlock  Action = "block"
	ActionDirect Action = "direct"
	ActionVPN    Action = "vpn"
)

type Category string

const (
	CategoryBlocked       Category = "blocked"
	CategoryPrivate       Category = "private"
	CategoryForceVPN      Category = "force-vpn"
	CategoryForceDirect   Category = "force-direct"
	CategoryBlockedDomain Category = "blocked-domains"
	CategoryBlockedIPv4   Category = "blocked-ipv4"
	CategoryBlockedIPv6   Category = "blocked-ipv6"
)

type Decision struct {
	Action   Action   `json:"action"`
	Category Category `json:"category,omitempty"`
	Matched  string   `json:"matched,omitempty"`
	Reason   string   `json:"reason"`
}

// Policy contains normalized domain suffixes and IP prefixes.
// Domain entries match the exact domain and all its subdomains.
type Policy struct {
	BlockedDomains      []string
	GeoBlockedDomains   []string
	BlockedPrefixes     []netip.Prefix
	PrivatePrefixes     []netip.Prefix
	ForceVPNDomains     []string
	ForceVPNPrefixes    []netip.Prefix
	ForceDirectDomains  []string
	ForceDirectPrefixes []netip.Prefix
	GeoBlockedPrefixes  []netip.Prefix
}

func (p Policy) DecideDomain(domain string) (Decision, bool) {
	name, err := NormalizeDomain(domain)
	if err != nil {
		return Decision{}, false
	}
	if matched, ok := matchDomain(p.BlockedDomains, name); ok {
		return Decision{Action: ActionBlock, Category: CategoryBlocked, Matched: matched, Reason: "user deny rule has highest priority"}, true
	}
	if matched, ok := matchDomain(p.ForceVPNDomains, name); ok {
		return Decision{Action: ActionVPN, Category: CategoryForceVPN, Matched: matched, Reason: "explicit Force VPN rule"}, true
	}
	if matched, ok := matchDomain(p.ForceDirectDomains, name); ok {
		return Decision{Action: ActionDirect, Category: CategoryForceDirect, Matched: matched, Reason: "explicit Force Direct rule"}, true
	}
	if matched, ok := matchDomain(p.GeoBlockedDomains, name); ok {
		return Decision{Action: ActionVPN, Category: CategoryBlockedDomain, Matched: matched, Reason: "destination is present in geographic block list"}, true
	}
	return Decision{Action: ActionDirect, Reason: "no rule matched; default action is DIRECT"}, true
}

func (p Policy) DecideIP(addr netip.Addr) Decision {
	if !addr.IsValid() {
		return Decision{Action: ActionDirect, Reason: "invalid or absent IP; no routing match"}
	}
	addr = addr.Unmap()
	if prefix, ok := firstContaining(p.BlockedPrefixes, addr); ok {
		return Decision{Action: ActionBlock, Category: CategoryBlocked, Matched: prefix.String(), Reason: "user deny rule has highest priority"}
	}
	if addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return Decision{Action: ActionDirect, Category: CategoryPrivate, Matched: addr.String(), Reason: "system-protected local or special-use address is kept DIRECT"}
	}
	if prefix, ok := firstContaining(p.PrivatePrefixes, addr); ok {
		return Decision{Action: ActionDirect, Category: CategoryPrivate, Matched: prefix.String(), Reason: "private or local network is kept DIRECT"}
	}
	if prefix, ok := firstContaining(p.ForceVPNPrefixes, addr); ok {
		return Decision{Action: ActionVPN, Category: CategoryForceVPN, Matched: prefix.String(), Reason: "explicit Force VPN rule"}
	}
	if prefix, ok := firstContaining(p.ForceDirectPrefixes, addr); ok {
		return Decision{Action: ActionDirect, Category: CategoryForceDirect, Matched: prefix.String(), Reason: "explicit Force Direct rule"}
	}
	if prefix, ok := firstContaining(p.GeoBlockedPrefixes, addr); ok {
		category := CategoryBlockedIPv4
		if addr.Is6() {
			category = CategoryBlockedIPv6
		}
		return Decision{Action: ActionVPN, Category: category, Matched: prefix.String(), Reason: "destination is present in geographic IP block list"}
	}
	return Decision{Action: ActionDirect, Reason: "no rule matched; default action is DIRECT"}
}

func matchDomain(entries []string, name string) (string, bool) {
	for _, entry := range entries {
		normalized, err := NormalizeDomain(entry)
		if err != nil {
			continue
		}
		if name == normalized || strings.HasSuffix(name, "."+normalized) {
			return normalized, true
		}
	}
	return "", false
}

func firstContaining(prefixes []netip.Prefix, addr netip.Addr) (netip.Prefix, bool) {
	for _, prefix := range prefixes {
		if prefix.IsValid() && prefix.Contains(addr) {
			return prefix, true
		}
	}
	return netip.Prefix{}, false
}
