package routing

import (
	"net/netip"
	"regexp"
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
var standardPrivateCIDRs = []string{
	"0.0.0.0/8", "10.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.168.0.0/16", "224.0.0.0/4", "240.0.0.0/4",
	"::/128", "::1/128", "fc00::/7", "fe80::/10", "ff00::/8",
}

// StandardPrivateCIDRs returns a copy of the baseline local and special-use
// networks protected by the private policy, independent of external GeoIP data.
func StandardPrivateCIDRs() []string {
	return append([]string(nil), standardPrivateCIDRs...)
}

var standardPrivatePrefixes = func() []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(standardPrivateCIDRs))
	for _, raw := range standardPrivateCIDRs {
		prefixes = append(prefixes, netip.MustParsePrefix(raw))
	}
	return prefixes
}()

type Policy struct {
	PrivateAction       Action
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

var privateDomainSuffixes = []string{
	"lan", "localdomain", "example", "invalid", "localhost",
	"test", "local", "home.arpa", "internal",
}

const privateDotlessDomainPattern = "regexp:^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$"

var privateDotlessDomainRE = regexp.MustCompile(strings.TrimPrefix(privateDotlessDomainPattern, "regexp:"))

// PrivateDomainPatterns returns the Xray matchers used for local/private names.
// Keep this list in the policy package so Explain and generated Xray rules agree.
func PrivateDomainPatterns() []string {
	patterns := make([]string, 0, len(privateDomainSuffixes)+1)
	for _, suffix := range privateDomainSuffixes {
		patterns = append(patterns, "domain:"+suffix)
	}
	return append(patterns, privateDotlessDomainPattern)
}

// IsPrivateDomain reports whether a normalized DNS name matches the local/private
// domain rules emitted by the Xray generator.
func IsPrivateDomain(domain string) bool {
	name, err := NormalizeDomain(domain)
	if err != nil {
		return false
	}
	if !strings.Contains(name, ".") && privateDotlessDomainRE.MatchString(name) {
		return true
	}
	for _, suffix := range privateDomainSuffixes {
		if name == suffix || strings.HasSuffix(name, "."+suffix) {
			return true
		}
	}
	return false
}


func (p Policy) DecideDomain(domain string) (Decision, bool) {
	name, err := NormalizeDomain(domain)
	if err != nil {
		return Decision{}, false
	}
	if matched, ok := matchDomain(p.BlockedDomains, name); ok {
		return Decision{Action: ActionBlock, Category: CategoryBlocked, Matched: matched, Reason: "user deny rule has highest priority"}, true
	}
	if IsPrivateDomain(name) {
		return p.privateDecision(name), true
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
	if prefix, ok := firstContaining(standardPrivatePrefixes, addr); ok {
		return p.privateDecision(prefix.String())
	}
	if addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return p.privateDecision(addr.String())
	}
	if prefix, ok := firstContaining(p.PrivatePrefixes, addr); ok {
		return p.privateDecision(prefix.String())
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

func (p Policy) privateDecision(matched string) Decision {
	action := p.PrivateAction
	if action == "" {
		action = ActionDirect
	}
	reason := "local or special-use destination is kept DIRECT"
	if action == ActionBlock {
		reason = "local or special-use destination is blocked by server-side policy"
	}
	return Decision{Action: action, Category: CategoryPrivate, Matched: matched, Reason: reason}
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
