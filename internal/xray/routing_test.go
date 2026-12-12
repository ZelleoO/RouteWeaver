package xray

import (
	"encoding/json"
	"testing"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
	"github.com/ZelleoO/RouteWeaver/internal/config"
	routingpolicy "github.com/ZelleoO/RouteWeaver/internal/routing"
)

func testPolicy() config.PolicyFile {
	return config.PolicyFile{
		SchemaVersion: "1.0",
		Policy: config.PolicySettings{
			Name: "test",
			Outbounds: config.Outbounds{Direct: "direct-out", VPN: "exit-out", Block: "blackhole-out"},
			DefaultAction: "direct",
		},
		Private: config.PrivateNetworks{IPv4: []string{"10.0.0.0/8"}, IPv6: []string{"fc00::/7"}},
	}
}

func TestGenerateRoutingOrderAndDefault(t *testing.T) {
	data := aggregate.Result{
		Domains: map[string][]string{
			"blocked": {"deny.example.net"},
			"force-vpn": {"deny.example.net", "vpn.example.net"},
			"force-direct": {"deny.example.net", "vpn.example.net", "direct.example.net"},
			"blocked-domains": {"deny.example.net", "vpn.example.net", "direct.example.net", "geo.example.net"},
		},
		Prefixes: map[string][]string{
			"blocked": {"198.51.100.0/24", "10.42.0.0/16"},
			"force-vpn": {"198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32", "fc00::/7"},
			"force-direct": {"203.0.113.0/24", "192.0.2.0/24"},
			"blocked-ipv4": {"100.64.0.0/10", "192.0.2.0/24"},
			"blocked-ipv6": {"2001:db8::/32", "fc00::/7"},
		},
		CanPublish: true,
	}
	encoded, err := GenerateRouting(testPolicy(), data)
	if err != nil { t.Fatal(err) }
	var fragment RoutingFragment
	if err := json.Unmarshal(encoded, &fragment); err != nil { t.Fatal(err) }
	if fragment.Routing.DomainStrategy != "IPOnDemand" { t.Fatalf("unexpected domain strategy: %s", fragment.Routing.DomainStrategy) }
	rules := fragment.Routing.Rules
	wantTags := []string{
		"rw-user-block-domains", "rw-user-block-ip", "rw-private-domains", "rw-private-ip",
		"rw-force-vpn-domains", "rw-force-vpn-ip",
		"rw-force-direct-domains", "rw-force-direct-ip",
		"rw-geo-block-domains", "rw-geo-block-ipv4", "rw-geo-block-ipv6",
		"rw-default-direct",
	}
	if len(rules) != len(wantTags) { t.Fatalf("got %d rules, want %d", len(rules), len(wantTags)) }
	for i, tag := range wantTags {
		if rules[i].RuleTag != tag { t.Fatalf("rule %d tag = %q, want %q", i, rules[i].RuleTag, tag) }
	}
	if rules[0].OutboundTag != "blackhole-out" || rules[1].OutboundTag != "blackhole-out" ||
		rules[2].OutboundTag != "direct-out" || rules[3].OutboundTag != "direct-out" ||
		rules[4].OutboundTag != "exit-out" || rules[6].OutboundTag != "direct-out" {
		t.Fatalf("unexpected outbound precedence: %+v", rules[:6])
	}
	wantPrivateDomains := routingpolicy.PrivateDomainPatterns()
	if len(rules[2].Domain) != len(wantPrivateDomains) {
		t.Fatalf("private domain matcher count = %d, want %d: %+v", len(rules[2].Domain), len(wantPrivateDomains), rules[2].Domain)
	}
	for i, want := range wantPrivateDomains {
		if rules[2].Domain[i] != want {
			t.Fatalf("private domain matcher %d = %q, want %q", i, rules[2].Domain[i], want)
		}
	}
	if len(rules[0].Domain) != 1 || len(rules[0].IP) != 0 ||
		len(rules[1].Domain) != 0 || len(rules[1].IP) != 1 {
		t.Fatalf("domain and IP selectors must be separate Xray rules: %+v", rules[:2])
	}
	if rules[0].Domain[0] != "geosite:ROUTEWEAVER_BLOCKED" { t.Fatalf("GeoSite selector missing: %+v", rules[0]) }
	if rules[1].IP[0] != "geoip:ROUTEWEAVER_BLOCKED" { t.Fatalf("GeoIP selector missing: %+v", rules[1]) }
	if len(rules[3].IP) < 13 { t.Fatalf("private IP rule missing standard CIDRs: %+v", rules[3]) }
	privateCIDRs := map[string]bool{}
	for _, cidr := range rules[3].IP { privateCIDRs[cidr] = true }
	for _, cidr := range []string{"10.0.0.0/8", "127.0.0.0/8", "fc00::/7", "fe80::/10"} {
		if !privateCIDRs[cidr] { t.Errorf("private IP rule missing %s: %+v", cidr, rules[3].IP) }
	}
	if rules[4].Domain[0] != "geosite:ROUTEWEAVER_FORCE_VPN" || rules[8].Domain[0] != "geosite:ROUTEWEAVER_BLOCKED_DOMAINS" { t.Fatalf("category GeoSite selectors missing: %+v", rules) }
	last := rules[len(rules)-1]
	if last.Network != "tcp,udp" || last.OutboundTag != "direct-out" {
		t.Fatalf("missing explicit DIRECT fallback: %+v", last)
	}
}

func TestGenerateRoutingBlocksPrivateDestinationsWhenConfigured(t *testing.T) {
	policy := testPolicy()
	policy.Policy.PrivateAction = "block"
	encoded, err := GenerateRouting(policy, aggregate.Result{CanPublish: true})
	if err != nil { t.Fatal(err) }
	var fragment RoutingFragment
	if err := json.Unmarshal(encoded, &fragment); err != nil { t.Fatal(err) }
	var domainRule, ipRule *RoutingRule
	for i := range fragment.Routing.Rules {
		switch fragment.Routing.Rules[i].RuleTag {
		case "rw-private-domains":
			domainRule = &fragment.Routing.Rules[i]
		case "rw-private-ip":
			ipRule = &fragment.Routing.Rules[i]
		}
	}
	if domainRule == nil || domainRule.OutboundTag != "blackhole-out" {
		t.Fatalf("private domain rule must use BLOCK outbound: %+v", domainRule)
	}
	if ipRule == nil || ipRule.OutboundTag != "blackhole-out" {
		t.Fatalf("private IP rule must use BLOCK outbound: %+v", ipRule)
	}
}

func TestGenerateRoutingIncludesBuiltInPrivateIPWithoutCustomRanges(t *testing.T) {
	policy := testPolicy()
	policy.Private = config.PrivateNetworks{}
	encoded, err := GenerateRouting(policy, aggregate.Result{CanPublish: true})
	if err != nil { t.Fatal(err) }
	var fragment RoutingFragment
	if err := json.Unmarshal(encoded, &fragment); err != nil { t.Fatal(err) }
	found := false
	for _, rule := range fragment.Routing.Rules {
		if rule.RuleTag == "rw-private-ip" {
			cidrs := map[string]bool{}
			for _, cidr := range rule.IP { cidrs[cidr] = true }
			found = rule.OutboundTag == "direct-out" && len(rule.IP) == 13 && cidrs["10.0.0.0/8"] && cidrs["fc00::/7"]
		}
	}
	if !found { t.Fatal("inline standard private CIDRs must be emitted without custom private_networks or GeoIP assets") }
}

func TestGenerateRoutingRejectsConflicts(t *testing.T) {
	_, err := GenerateRouting(testPolicy(), aggregate.Result{
		Conflicts: []aggregate.Conflict{{Kind: "domain-overlap"}}, CanPublish: false,
	})
	if err == nil { t.Fatal("expected unresolved conflict rejection") }
}

func TestGenerateRoutingRejectsDuplicateOutboundTags(t *testing.T) {
	policy := testPolicy()
	policy.Policy.Outbounds.VPN = policy.Policy.Outbounds.Direct
	if _, err := GenerateRouting(policy, aggregate.Result{CanPublish: true}); err == nil {
		t.Fatal("expected duplicate outbound tag rejection")
	}
}

func TestGenerateRoutingRejectsNonDirectDefault(t *testing.T) {
	policy := testPolicy()
	policy.Policy.DefaultAction = "vpn"
	if _, err := GenerateRouting(policy, aggregate.Result{CanPublish: true}); err == nil {
		t.Fatal("expected non-DIRECT default rejection")
	}
}

func TestGenerateRoutingAllowsResolvedManualConflict(t *testing.T) {
	_, err := GenerateRouting(testPolicy(), aggregate.Result{
		Conflicts: []aggregate.Conflict{{Kind: "domain-overlap", Resolved: true, WinnerCategory: "force-direct"}},
		CanPublish: true,
	})
	if err != nil { t.Fatalf("resolved conflict should allow Xray generation: %v", err) }
}

func TestGenerateRoutingAddsDNSConfigAndHighestPriorityRoute(t *testing.T) {
	policy := testPolicy()
	policy.DNS = &config.DNSPolicy{
		Route: "vpn", Tag: "routeweaver-dns", QueryStrategy: "UseIP",
		Servers: []config.DNSServer{{Address: "https://1.1.1.1/dns-query", TimeoutMS: 4000}},
	}
	encoded, err := GenerateRouting(policy, aggregate.Result{CanPublish: true})
	if err != nil { t.Fatal(err) }
	var fragment RoutingFragment
	if err := json.Unmarshal(encoded, &fragment); err != nil { t.Fatal(err) }
	if fragment.DNS == nil || fragment.DNS.Tag != "routeweaver-dns" || len(fragment.DNS.Servers) != 1 { t.Fatalf("unexpected DNS config: %+v", fragment.DNS) }
	if !fragment.DNS.DisableFallback { t.Fatal("generated DNS policy must fail closed instead of falling back to system DNS") }
	if len(fragment.Routing.Rules) == 0 { t.Fatal("DNS routing rule is missing") }
	first := fragment.Routing.Rules[0]
	if first.RuleTag != "rw-dns-upstream" || len(first.InboundTag) != 1 || first.InboundTag[0] != "routeweaver-dns" || first.OutboundTag != "exit-out" {
		t.Fatalf("DNS upstream must be routed through VPN before user rules: %+v", first)
	}
	if fragment.DNSReplaceExisting { t.Fatal("DNS replacement must default to false") }
}

func TestGenerateRoutingCanRouteDNSDirect(t *testing.T) {
	policy := testPolicy()
	policy.DNS = &config.DNSPolicy{Route: "direct", Tag: "rw-dns", Servers: []config.DNSServer{{Address: "1.1.1.1"}}}
	encoded, err := GenerateRouting(policy, aggregate.Result{CanPublish: true})
	if err != nil { t.Fatal(err) }
	var fragment RoutingFragment
	if err := json.Unmarshal(encoded, &fragment); err != nil { t.Fatal(err) }
	if fragment.Routing.Rules[0].OutboundTag != "direct-out" { t.Fatalf("DNS route = %q, want direct-out", fragment.Routing.Rules[0].OutboundTag) }
}
