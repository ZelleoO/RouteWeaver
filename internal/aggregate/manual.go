package aggregate

import (
	"net/netip"

	"github.com/ZelleoO/RouteWeaver/internal/routing"
	"github.com/ZelleoO/RouteWeaver/internal/sources"
)

// FromManualOverrides converts local administrator lists into trusted
// aggregate inputs. Policy precedence resolves overlaps with external feeds.
func FromManualOverrides(policy routing.Policy) []SourceData {
	var result []SourceData
	appendManual := func(id, category, format string, domains []string, prefixes []netip.Prefix) {
		if len(domains) == 0 && len(prefixes) == 0 {
			return
		}
		parsed := sources.ParsedList{
			Domains: append([]string(nil), domains...),
			Prefixes: append([]netip.Prefix(nil), prefixes...),
		}
		parsed.Stats.InputEntries = len(parsed.Domains) + len(parsed.Prefixes)
		parsed.Stats.UniqueEntries = parsed.Stats.InputEntries
		result = append(result, SourceData{
			SourceID: id, Category: category, Format: format,
			LicenseName: "LOCAL-ADMIN", RedistributionAllowed: true,
			Manual: true, Parsed: parsed,
		})
	}

	appendManual("manual-overrides-blocked", "blocked", "mixed-list", policy.BlockedDomains, policy.BlockedPrefixes)
	appendManual("manual-overrides-force-vpn", "force-vpn", "mixed-list", policy.ForceVPNDomains, policy.ForceVPNPrefixes)
	appendManual("manual-overrides-force-direct", "force-direct", "mixed-list", policy.ForceDirectDomains, policy.ForceDirectPrefixes)
	appendManual("manual-overrides-geo-domains", "blocked-domains", "domain-list", policy.GeoBlockedDomains, nil)

	var ipv4, ipv6 []netip.Prefix
	for _, prefix := range policy.GeoBlockedPrefixes {
		if prefix.Addr().Is4() {
			ipv4 = append(ipv4, prefix)
		} else if prefix.Addr().Is6() {
			ipv6 = append(ipv6, prefix)
		}
	}
	appendManual("manual-overrides-geo-ipv4", "blocked-ipv4", "ip-list", nil, ipv4)
	appendManual("manual-overrides-geo-ipv6", "blocked-ipv6", "ip-list", nil, ipv6)
	return result
}
