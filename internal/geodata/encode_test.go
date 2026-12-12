package geodata

import (
	"encoding/binary"
	"net/netip"
	"testing"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
)

func fields(t *testing.T, data []byte) map[uint64][][]byte {
	t.Helper()
	out := map[uint64][][]byte{}
	for len(data) > 0 {
		tag, n := binary.Uvarint(data); if n <= 0 { t.Fatal("invalid protobuf tag") }; data = data[n:]
		field, wire := tag>>3, tag&7
		switch wire {
		case 0:
			value, m := binary.Uvarint(data); if m <= 0 { t.Fatal("invalid varint") }; data = data[m:]; out[field] = append(out[field], binary.AppendUvarint(nil, value))
		case 2:
			length, m := binary.Uvarint(data); if m <= 0 || uint64(len(data)-m) < length { t.Fatal("invalid length-delimited field") }
			data = data[m:]; value := append([]byte(nil), data[:length]...); data = data[length:]
			out[field] = append(out[field], value)
		default: t.Fatalf("unexpected wire type %d", wire)
		}
	}
	return out
}

func TestEncodeProducesXrayGeoSiteAndGeoIPWireFormat(t *testing.T) {
	got, err := Encode(aggregate.Result{
		Domains: map[string][]string{"blocked-domains": {"example.org"}, "force-vpn": {"vpn.example"}},
		Prefixes: map[string][]string{"blocked-ipv4": {"203.0.113.0/24"}, "blocked-ipv6": {"2001:db8::/32"}},
		CanPublish: true,
	})
	if err != nil { t.Fatal(err) }
	siteList := fields(t, got.GeoSite)
	if len(siteList[1]) != 2 { t.Fatalf("GeoSiteList entries = %d, want 2", len(siteList[1])) }
	foundDomain := false
	for _, raw := range siteList[1] {
		entry := fields(t, raw)
		for _, rawDomain := range entry[2] {
			domain := fields(t, rawDomain)
			if string(domain[2][0]) == "example.org" { foundDomain = true }
		}
	}
	if !foundDomain { t.Fatal("GeoSite domain entry missing") }
	ipList := fields(t, got.GeoIP)
	if len(ipList[1]) != 4 { t.Fatalf("GeoIPList entries = %d, want 4 including PRIVATE and ROUTEWEAVER_PRIVATE categories", len(ipList[1])) }
	for _, raw := range ipList[1] {
		entry := fields(t, raw)
		for _, rawCIDR := range entry[2] {
			cidr := fields(t, rawCIDR)
			if len(cidr[1]) != 1 || len(cidr[2]) != 1 { t.Fatalf("invalid CIDR protobuf: %+v", cidr) }
			addressBytes := len(cidr[1][0])
			prefix, n := binary.Uvarint(cidr[2][0])
			if n <= 0 || (addressBytes != 4 && addressBytes != 16) || prefix > uint64(addressBytes*8) {
				t.Fatalf("invalid CIDR prefix length: %+v", cidr)
			}
		}
	}
}

func TestEncodeRejectsUnresolvedConflicts(t *testing.T) {
	if _, err := Encode(aggregate.Result{CanPublish:false}); err == nil { t.Fatal("expected unresolved conflict rejection") }
}

func TestEncodeWithPrivateIncludesEffectiveProtectedRanges(t *testing.T) {
	got, err := EncodeWithPrivate(aggregate.Result{CanPublish:true}, []netip.Prefix{
		netip.MustParsePrefix("10.2.3.4/8"),
		netip.MustParsePrefix("fc00::1/7"),
		netip.MustParsePrefix("10.0.0.0/8"),
	})
	if err != nil { t.Fatal(err) }
	list := fields(t, got.GeoIP)
	if len(list[1]) != 2 { t.Fatalf("GeoIP entries = %d, want PRIVATE and ROUTEWEAVER_PRIVATE", len(list[1])) }
	entries := map[string]map[uint64][][]byte{}
	for _, raw := range list[1] {
		entry := fields(t, raw)
		entries[string(entry[1][0])] = entry
	}
	for _, code := range []string{"PRIVATE", "ROUTEWEAVER_PRIVATE"} {
		entry, ok := entries[code]
		if !ok { t.Fatalf("GeoIP code %q missing", code) }
		if len(entry[2]) != 13 { t.Fatalf("%s CIDRs = %d, want 13 standard unique prefixes", code, len(entry[2])) }
	}
}

func TestEncodeWithPrivateRejectsInvalidMappedPrefix(t *testing.T) {
	_, err := EncodeWithPrivate(aggregate.Result{CanPublish:true}, []netip.Prefix{netip.MustParsePrefix("::ffff:192.0.2.0/120")})
	if err == nil { t.Fatal("expected IPv4-mapped IPv6 prefix rejection") }
}
