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
	if len(ipList[1]) != 2 { t.Fatalf("GeoIPList entries = %d, want 2", len(ipList[1])) }
	for _, raw := range ipList[1] {
		entry := fields(t, raw)
		for _, rawCIDR := range entry[2] {
			cidr := fields(t, rawCIDR)
			if len(cidr[1]) != 1 || len(cidr[2]) != 1 { t.Fatalf("invalid CIDR protobuf: %+v", cidr) }; prefix, n := binary.Uvarint(cidr[2][0]); if n <= 0 || (len(cidr[1][0]) == 4 && prefix != 24) || (len(cidr[1][0]) == 16 && prefix != 32) { t.Fatalf("invalid CIDR prefix length: %+v", cidr) }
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
	if len(list[1]) != 1 { t.Fatalf("GeoIP entries = %d, want one private entry", len(list[1])) }
	entry := fields(t, list[1][0])
	if string(entry[1][0]) != "ROUTEWEAVER_PRIVATE" { t.Fatalf("private code = %q", entry[1][0]) }
	if len(entry[2]) != 2 { t.Fatalf("private CIDRs = %d, want 2 unique masked prefixes", len(entry[2])) }
}

func TestEncodeWithPrivateRejectsInvalidMappedPrefix(t *testing.T) {
	_, err := EncodeWithPrivate(aggregate.Result{CanPublish:true}, []netip.Prefix{netip.MustParsePrefix("::ffff:192.0.2.0/120")})
	if err == nil { t.Fatal("expected IPv4-mapped IPv6 prefix rejection") }
}


func TestResourceAliasIsContentAddressed(t *testing.T) {
	first := []byte("geodata-one")
	second := []byte("geodata-two")
	alias := ResourceAlias(first)
	if alias == "" || !ValidResourceAlias(alias) { t.Fatalf("invalid alias %q", alias) }
	if got := ResourceAlias(first); got != alias { t.Fatalf("alias is not deterministic: %q != %q", got, alias) }
	if got := ResourceAlias(second); got == alias { t.Fatalf("different data produced the same alias %q", alias) }
	site, err := ResourceFileName("geosite", alias)
	if err != nil || site != "geosite_"+alias+".dat" { t.Fatalf("unexpected GeoSite filename %q, err=%v", site, err) }
	ip, err := ResourceFileName("geoip", alias)
	if err != nil || ip != "geoip_"+alias+".dat" { t.Fatalf("unexpected GeoIP filename %q, err=%v", ip, err) }
	if _, err := ResourceFileName("unknown", alias); err == nil { t.Fatal("unsupported GeoData kind should fail") }
	if _, err := ResourceFileName("geosite", "../escape"); err == nil { t.Fatal("unsafe alias should fail") }
}
