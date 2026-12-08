package xray

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
	"github.com/ZelleoO/RouteWeaver/internal/config"
)

type RoutingFragment struct {
	Routing RoutingObject `json:"routing"`
}

type RoutingObject struct {
	DomainStrategy string        `json:"domainStrategy"`
	Rules          []RoutingRule `json:"rules"`
}

type RoutingRule struct {
	RuleTag     string   `json:"ruleTag"`
	Domain      []string `json:"domain,omitempty"`
	IP          []string `json:"ip,omitempty"`
	Network     string   `json:"network,omitempty"`
	OutboundTag string   `json:"outboundTag"`
}

// GenerateRouting creates a standalone Xray routing fragment.
// Domain and IP selectors are separate rules because Xray combines selector
// fields with AND semantics. IPOnDemand preserves category priority across
// domain and IP representations. The final tcp,udp rule enforces DIRECT default.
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

	var rules []RoutingRule
	appendRules := func(tag, outbound string, domains, ips []string) {
		domains = domainPatterns(domains)
		ips = uniqueSorted(ips)
		if len(domains) > 0 {
			rules = append(rules, RoutingRule{
				RuleTag: tag + "-domains", Domain: domains, OutboundTag: outbound,
			})
		}
		if len(ips) > 0 {
			rules = append(rules, RoutingRule{
				RuleTag: tag + "-ip", IP: ips, OutboundTag: outbound,
			})
		}
	}

	// 1. User deny rules always precede manual route exceptions.
	appendRules("rw-user-block", block, data.Domains["blocked"], data.Prefixes["blocked"])

	// 2. Local/private networks are protected and kept DIRECT.
	privateIPs := append(append([]string{}, policy.Private.IPv4...), policy.Private.IPv6...)
	privateDomains := []string{
		"lan", "localdomain", "example", "invalid", "localhost",
		"test", "local", "home.arpa", "internal",
		"regexp:^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$",
	}
	rules = append(rules, RoutingRule{
		RuleTag: "rw-private-domains", Domain: privateDomainPatterns(privateDomains), OutboundTag: direct,
	})
	appendRules("rw-private", direct, nil, privateIPs)

	// 3-4. Explicit administrator overrides.
	appendRules("rw-force-vpn", vpn, data.Domains["force-vpn"], data.Prefixes["force-vpn"])
	appendRules("rw-force-direct", direct, data.Domains["force-direct"], data.Prefixes["force-direct"])

	// 5. Geographical block lists are sent through the VPN EXIT.
	appendRules("rw-geo-block-domains", vpn, data.Domains["blocked-domains"], nil)
	appendRules("rw-geo-block-ipv4", vpn, nil, data.Prefixes["blocked-ipv4"])
	appendRules("rw-geo-block-ipv6", vpn, nil, data.Prefixes["blocked-ipv6"])

	// Explicit catch-all: do not depend on the first outbound's position.
	rules = append(rules, RoutingRule{
		RuleTag: "rw-default-direct", Network: "tcp,udp", OutboundTag: direct,
	})

	fragment := RoutingFragment{Routing: RoutingObject{
		DomainStrategy: "IPOnDemand",
		Rules: rules,
	}}
	var output bytes.Buffer
	encoder := json.NewEncoder(&output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(fragment); err != nil {
		return nil, fmt.Errorf("encode Xray routing fragment: %w", err)
	}
	return output.Bytes(), nil
}

func privateDomainPatterns(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if strings.HasPrefix(value, "regexp:") {
			result = append(result, value)
		} else {
			result = append(result, "domain:"+value)
		}
	}
	return result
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
