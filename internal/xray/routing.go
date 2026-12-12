package xray

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
	"github.com/ZelleoO/RouteWeaver/internal/config"
	"github.com/ZelleoO/RouteWeaver/internal/routing"
)

type RoutingFragment struct {
	Routing RoutingObject `json:"routing"`
	DNS *DNSConfig `json:"dns,omitempty"`
	DNSReplaceExisting bool `json:"dnsReplaceExisting,omitempty"`
}

type RoutingObject struct {
	DomainStrategy string        `json:"domainStrategy"`
	Rules          []RoutingRule `json:"rules"`
}

type RoutingRule struct {
	RuleTag     string   `json:"ruleTag"`
	InboundTag  []string `json:"inboundTag,omitempty"`
	Domain      []string `json:"domain,omitempty"`
	IP          []string `json:"ip,omitempty"`
	Network     string   `json:"network,omitempty"`
	OutboundTag string   `json:"outboundTag"`
}

// GenerateRouting creates a standalone Xray routing fragment.
// Domain and IP selectors are separate rules because Xray combines selector
// fields with AND semantics. Rule order is authoritative across domain and IP
// representations: an earlier matching domain rule wins before a later IP rule
// can be evaluated. IPOnDemand resolves names when an IP rule is reached. The
// final tcp,udp rule enforces DIRECT default.
func GenerateRouting(policy config.PolicyFile, data aggregate.Result) ([]byte, error) {
	if !data.CanPublish {
		return nil, fmt.Errorf("refusing to generate Xray routing from an aggregate with unresolved conflicts")
	}
	direct := strings.TrimSpace(policy.Policy.Outbounds.Direct)
	vpn := strings.TrimSpace(policy.Policy.Outbounds.VPN)
	block := strings.TrimSpace(policy.Policy.Outbounds.Block)
	if direct == "" || vpn == "" || block == "" || direct == vpn || direct == block || vpn == block {
		return nil, fmt.Errorf("direct, vpn and block outbound tags must be non-empty and unique")
	}
	if policy.Policy.DefaultAction != "direct" {
		return nil, fmt.Errorf("v1 Xray generator requires DIRECT as the default action")
	}
	privateAction := strings.TrimSpace(policy.Policy.PrivateAction)
	if privateAction == "" {
		privateAction = "direct"
	}
	if privateAction != "direct" && privateAction != "block" {
		return nil, fmt.Errorf("policy.private_action must be direct or block")
	}
	privateOutbound := direct
	if privateAction == "block" {
		privateOutbound = block
	}

	var rules []RoutingRule
	var dnsConfig *DNSConfig
	if policy.DNS != nil {
		if err := policy.DNS.Validate(); err != nil { return nil, fmt.Errorf("validate DNS policy: %w", err) }
		if policy.DNS.Tag == direct || policy.DNS.Tag == vpn || policy.DNS.Tag == block { return nil, fmt.Errorf("DNS tag must be distinct from outbound tags") }
		dns := GenerateDNS(*policy.DNS)
		dnsConfig = &dns
		outbound := direct
		if policy.DNS.Route == "vpn" { outbound = vpn }
		rules = append(rules, RoutingRule{RuleTag: "rw-dns-upstream", InboundTag: []string{policy.DNS.Tag}, OutboundTag: outbound})
	}
	appendGeoSite := func(tag, outbound, category string, domains []string) {
		if len(domains) == 0 { return }
		rules = append(rules, RoutingRule{RuleTag: tag, Domain: []string{"geosite:" + category}, OutboundTag: outbound})
	}
	appendGeoIP := func(tag, outbound, category string, prefixes []string) {
		if len(prefixes) == 0 { return }
		rules = append(rules, RoutingRule{RuleTag: tag, IP: []string{"geoip:" + category}, OutboundTag: outbound})
	}

	// 1. User deny rules always precede manual route exceptions.
	appendGeoSite("rw-user-block-domains", block, "ROUTEWEAVER_BLOCKED", data.Domains["blocked"])
	appendGeoIP("rw-user-block-ip", block, "ROUTEWEAVER_BLOCKED", data.Prefixes["blocked"])

	// 2. Local/private domains remain inline; private IP ranges are in GeoIP.
	rules = append(rules, RoutingRule{
		RuleTag: "rw-private-domains", Domain: routing.PrivateDomainPatterns(), OutboundTag: privateOutbound,
	})
	// Xray's built-in geoip:private covers the server's standard private and
	// special-use ranges even when an operator omits custom private_networks.
	rules = append(rules, RoutingRule{
		RuleTag: "rw-private-ip", IP: []string{"geoip:private"}, OutboundTag: privateOutbound,
	})
	privateIPs := append(append([]string{}, policy.Private.IPv4...), policy.Private.IPv6...)
	appendGeoIP("rw-private-custom-ip", privateOutbound, "ROUTEWEAVER_PRIVATE", privateIPs)

	// 3-4. Explicit administrator overrides.
	appendGeoSite("rw-force-vpn-domains", vpn, "ROUTEWEAVER_FORCE_VPN", data.Domains["force-vpn"])
	appendGeoIP("rw-force-vpn-ip", vpn, "ROUTEWEAVER_FORCE_VPN", data.Prefixes["force-vpn"])
	appendGeoSite("rw-force-direct-domains", direct, "ROUTEWEAVER_FORCE_DIRECT", data.Domains["force-direct"])
	appendGeoIP("rw-force-direct-ip", direct, "ROUTEWEAVER_FORCE_DIRECT", data.Prefixes["force-direct"])

	// 5. Geographic block lists are sent through the VPN EXIT.
	appendGeoSite("rw-geo-block-domains", vpn, "ROUTEWEAVER_BLOCKED_DOMAINS", data.Domains["blocked-domains"])
	appendGeoIP("rw-geo-block-ipv4", vpn, "ROUTEWEAVER_BLOCKED_IPV4", data.Prefixes["blocked-ipv4"])
	appendGeoIP("rw-geo-block-ipv6", vpn, "ROUTEWEAVER_BLOCKED_IPV6", data.Prefixes["blocked-ipv6"])

	// Explicit catch-all: do not depend on the first outbound's position.
	rules = append(rules, RoutingRule{
		RuleTag: "rw-default-direct", Network: "tcp,udp", OutboundTag: direct,
	})

	fragment := RoutingFragment{Routing: RoutingObject{
		DomainStrategy: "IPOnDemand",
		Rules: rules,
	}, DNS: dnsConfig}
	if policy.DNS != nil { fragment.DNSReplaceExisting = policy.DNS.ReplaceExisting }
	var output bytes.Buffer
	encoder := json.NewEncoder(&output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(fragment); err != nil {
		return nil, fmt.Errorf("encode Xray routing fragment: %w", err)
	}
	return output.Bytes(), nil
}

func domainPatterns(values []string) []string {
	values = uniqueSorted(values)
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, "domain:"+value)
	}
	return result
}

func uniqueSorted(values []string) []string {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value != "" {
			set[value] = struct{}{}
		}
	}
	result := make([]string, 0, len(set))
	for value := range set {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
