package geodata

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
)

// Artifacts contains Xray-core-compatible protobuf GeoSiteList and GeoIPList assets.
type Artifacts struct { GeoSite []byte; GeoIP []byte }

type category struct { key, code string }

var categories = []category{
	{"blocked", "ROUTEWEAVER_BLOCKED"},
	{"force-vpn", "ROUTEWEAVER_FORCE_VPN"},
	{"force-direct", "ROUTEWEAVER_FORCE_DIRECT"},
	{"blocked-domains", "ROUTEWEAVER_BLOCKED_DOMAINS"},
	{"blocked-ipv4", "ROUTEWEAVER_BLOCKED_IPV4"},
	{"blocked-ipv6", "ROUTEWEAVER_BLOCKED_IPV6"},
}

// Encode serializes deterministic GeoSiteList and GeoIPList protobuf assets.
// The wire schema is pinned to Xray-core common/geodata/geodat.proto.
func Encode(result aggregate.Result) (Artifacts, error) {
	return EncodeWithPrivate(result, nil)
}

// EncodeWithPrivate adds the effective protected/private prefixes from the
// routing policy to the ROUTEWEAVER_PRIVATE GeoIP entry. These ranges are
// policy data, not external aggregate sources, so they are passed separately.
func EncodeWithPrivate(result aggregate.Result, privatePrefixes []netip.Prefix) (Artifacts, error) {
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
	private := make([]string, 0, len(privatePrefixes))
	for _, prefix := range privatePrefixes {
		if !prefix.IsValid() { return Artifacts{}, fmt.Errorf("invalid private prefix %q", prefix) }
		if prefix.Addr().Is4In6() { return Artifacts{}, fmt.Errorf("IPv4-mapped IPv6 private prefix is not supported: %s", prefix) }
		private = append(private, prefix.Masked().String())
	}
	if len(private) > 0 {
		sort.Strings(private)
		var entry []byte
		entry = appendString(entry, 1, "ROUTEWEAVER_PRIVATE")
		for _, raw := range unique(private) {
			prefix, err := netip.ParsePrefix(raw)
			if err != nil { return Artifacts{}, fmt.Errorf("invalid private prefix %q: %w", raw, err) }
			cidr := appendBytes(nil, 1, prefix.Addr().AsSlice())
			cidr = appendVarint(cidr, 2, uint64(prefix.Bits()))
			entry = appendBytes(entry, 2, cidr)
		}
		ips = appendBytes(ips, 1, entry)
	}
	return Artifacts{GeoSite: sites, GeoIP: ips}, nil
}

func unique(values []string) []string {
	if len(values) < 2 { return values }
	out := values[:1]
	for _, value := range values[1:] { if value != out[len(out)-1] { out = append(out, value) } }
	return out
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


// ResourceAlias returns a stable, content-derived Xray external GeoData alias.
func ResourceAlias(data []byte) string {
	if len(data) == 0 { return "" }
	sum := sha256.Sum256(data)
	return "routeweaver_" + hex.EncodeToString(sum[:8])
}

// ValidResourceAlias reports whether alias is a safe RouteWeaver resource alias.
func ValidResourceAlias(alias string) bool {
	const prefix = "routeweaver_"
	if !strings.HasPrefix(alias, prefix) || len(alias) != len(prefix)+16 { return false }
	_, err := hex.DecodeString(strings.TrimPrefix(alias, prefix))
	return err == nil
}

// ResourceFileName returns the Xray/3x-ui custom GeoSite or GeoIP filename.
func ResourceFileName(kind, alias string) (string, error) {
	if kind != "geosite" && kind != "geoip" { return "", fmt.Errorf("unsupported GeoData kind %q", kind) }
	if !ValidResourceAlias(alias) { return "", fmt.Errorf("invalid RouteWeaver GeoData alias %q", alias) }
	return kind + "_" + alias + ".dat", nil
}
