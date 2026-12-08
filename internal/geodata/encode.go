package geodata

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"sort"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
)

// Artifacts contains Xray-core-compatible protobuf GeoSiteList and GeoIPList assets.
type Artifacts struct { GeoSite []byte; GeoIP []byte }

type category struct { key, code string }

var categories = []category{
	{"blocked", "ROUTEWEAVER_BLOCKED"},
	{"private", "ROUTEWEAVER_PRIVATE"},
	{"force-vpn", "ROUTEWEAVER_FORCE_VPN"},
	{"force-direct", "ROUTEWEAVER_FORCE_DIRECT"},
	{"blocked-domains", "ROUTEWEAVER_BLOCKED_DOMAINS"},
	{"blocked-ipv4", "ROUTEWEAVER_BLOCKED_IPV4"},
	{"blocked-ipv6", "ROUTEWEAVER_BLOCKED_IPV6"},
}

// Encode serializes deterministic GeoSiteList and GeoIPList protobuf assets.
// The wire schema is pinned to Xray-core common/geodata/geodat.proto.
func Encode(result aggregate.Result) (Artifacts, error) {
	if !result.CanPublish { return Artifacts{}, fmt.Errorf("cannot generate geodata from unresolved conflicts") }
	var sites, ips []byte
	for _, c := range categories {
		domains := append([]string(nil), result.Domains[c.key]...)
		sort.Strings(domains)
		if len(domains) > 0 {
			var entry []byte
			entry = appendString(entry, 1, c.code)
			for _, domain := range domains {
				d := appendVarint(nil, 1, 2) // Domain.Type = Domain
				d = appendString(d, 2, domain)
				entry = appendBytes(entry, 2, d)
			}
			sites = appendBytes(sites, 1, entry)
		}
		prefixes := append([]string(nil), result.Prefixes[c.key]...)
		sort.Strings(prefixes)
		if len(prefixes) > 0 {
			var entry []byte
			entry = appendString(entry, 1, c.code)
			for _, raw := range prefixes {
				prefix, err := netip.ParsePrefix(raw)
				if err != nil { return Artifacts{}, fmt.Errorf("invalid %s prefix %q: %w", c.key, raw, err) }
				prefix = prefix.Masked()
				if prefix.Addr().Is4In6() { return Artifacts{}, fmt.Errorf("IPv4-mapped IPv6 prefix is not supported: %s", raw) }
				cidr := appendBytes(nil, 1, prefix.Addr().AsSlice())
				cidr = appendVarint(cidr, 2, uint64(prefix.Bits()))
				entry = appendBytes(entry, 2, cidr)
			}
			ips = appendBytes(ips, 1, entry)
		}
	}
	return Artifacts{GeoSite: sites, GeoIP: ips}, nil
}

func appendTag(dst []byte, field int, wire uint64) []byte {
	return binary.AppendUvarint(dst, uint64(field<<3)|wire)
}
func appendVarint(dst []byte, field int, value uint64) []byte {
	dst = appendTag(dst, field, 0)
	return binary.AppendUvarint(dst, value)
}
func appendString(dst []byte, field int, value string) []byte {
	return appendBytes(dst, field, []byte(value))
}
func appendBytes(dst []byte, field int, value []byte) []byte {
	dst = appendTag(dst, field, 2)
	dst = binary.AppendUvarint(dst, uint64(len(value)))
	return append(dst, value...)
}
