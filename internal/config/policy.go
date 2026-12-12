package config

import (
	"fmt"
	"io"
	"net/netip"
	"os"

	"gopkg.in/yaml.v3"
)

type PolicyFile struct {
	SchemaVersion string         `yaml:"schema_version"`
	Policy        PolicySettings `yaml:"policy"`
	Private       PrivateNetworks `yaml:"private_networks"`
	DNS           *DNSPolicy      `yaml:"dns,omitempty"`
}

type PolicySettings struct {
	Name          string        `yaml:"name"`
	Outbounds     Outbounds     `yaml:"outbounds"`
	DefaultAction string        `yaml:"default_action"`
	PrivateAction string        `yaml:"private_action,omitempty"`
	Precedence    []Rule        `yaml:"precedence"`
}

type Outbounds struct {
	Direct string `yaml:"direct"`
	VPN    string `yaml:"vpn"`
	Block  string `yaml:"block"`
}

type Rule struct {
	Category  string `yaml:"category"`
	Action    string `yaml:"action"`
	Protected bool   `yaml:"protected,omitempty"`
}

type PrivateNetworks struct {
	IPv4 []string `yaml:"ipv4"`
	IPv6 []string `yaml:"ipv6"`
}

var expectedPrecedence = []Rule{
	{Category: "blocked", Action: "block", Protected: true},
	{Category: "private", Action: "direct", Protected: true},
	{Category: "force-vpn", Action: "vpn"},
	{Category: "force-direct", Action: "direct"},
	{Category: "blocked-domains", Action: "vpn"},
	{Category: "blocked-ipv4", Action: "vpn"},
	{Category: "blocked-ipv6", Action: "vpn"},
}

// LoadPolicyFile parses a YAML policy with unknown-field rejection.
func LoadPolicyFile(path string) (PolicyFile, error) {
	file, err := os.Open(path)
	if err != nil {
		return PolicyFile{}, fmt.Errorf("open policy: %w", err)
	}
	defer file.Close()
	return DecodePolicy(file)
}

// DecodePolicy parses and validates a single YAML policy document.
func DecodePolicy(reader io.Reader) (PolicyFile, error) {
	decoder := yaml.NewDecoder(reader)
	decoder.KnownFields(true)
	var policy PolicyFile
	if err := decoder.Decode(&policy); err != nil {
		return PolicyFile{}, fmt.Errorf("decode policy YAML: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return PolicyFile{}, fmt.Errorf("policy YAML must contain exactly one document")
		}
		return PolicyFile{}, fmt.Errorf("read trailing YAML document: %w", err)
	}
	if err := policy.Validate(); err != nil {
		return PolicyFile{}, err
	}
	return policy, nil
}

func (p PolicyFile) Validate() error {
	if p.SchemaVersion != "1.0" {
		return fmt.Errorf("unsupported schema_version %q; expected 1.0", p.SchemaVersion)
	}
	if p.Policy.Name == "" {
		return fmt.Errorf("policy.name is required")
	}
	if p.Policy.Outbounds.Direct == "" || p.Policy.Outbounds.VPN == "" || p.Policy.Outbounds.Block == "" {
		return fmt.Errorf("outbounds.direct, outbounds.vpn and outbounds.block are required")
	}
	if p.Policy.Outbounds.Direct == p.Policy.Outbounds.VPN ||
		p.Policy.Outbounds.Direct == p.Policy.Outbounds.Block ||
		p.Policy.Outbounds.VPN == p.Policy.Outbounds.Block {
		return fmt.Errorf("outbound tags must be unique")
	}
	if p.Policy.DefaultAction != "direct" {
		return fmt.Errorf("policy.default_action must be direct in v1")
	}
	privateAction := p.Policy.PrivateAction
	if privateAction == "" {
		privateAction = "direct"
	}
	if privateAction != "direct" && privateAction != "block" {
		return fmt.Errorf("policy.private_action must be direct or block")
	}
	if len(p.Policy.Precedence) != len(expectedPrecedence) {
		return fmt.Errorf("policy.precedence must contain exactly %d v1 rules", len(expectedPrecedence))
	}
	for i, expected := range expectedPrecedence {
		if expected.Category == "private" {
			expected.Action = privateAction
		}
		actual := p.Policy.Precedence[i]
		if actual.Category != expected.Category || actual.Action != expected.Action || actual.Protected != expected.Protected {
			return fmt.Errorf("policy.precedence[%d] must be category=%q action=%q protected=%t", i, expected.Category, expected.Action, expected.Protected)
		}
	}
	for _, item := range append(append([]string{}, p.Private.IPv4...), p.Private.IPv6...) {
		prefix, err := netip.ParsePrefix(item)
		if err != nil {
			return fmt.Errorf("invalid private network %q: %w", item, err)
		}
		if prefix.String() != item {
			return fmt.Errorf("private network %q must be canonical CIDR", item)
		}
	}
	for _, item := range p.Private.IPv4 {
		prefix, _ := netip.ParsePrefix(item)
		if !prefix.Addr().Is4() {
			return fmt.Errorf("private_networks.ipv4 contains non-IPv4 prefix %q", item)
		}
	}
	for _, item := range p.Private.IPv6 {
		prefix, _ := netip.ParsePrefix(item)
		if !prefix.Addr().Is6() {
			return fmt.Errorf("private_networks.ipv6 contains non-IPv6 prefix %q", item)
		}
	}
	if p.DNS != nil {
		if err := p.DNS.Validate(); err != nil { return fmt.Errorf("dns policy: %w", err) }
		if p.DNS.Tag == p.Policy.Outbounds.Direct || p.DNS.Tag == p.Policy.Outbounds.VPN || p.DNS.Tag == p.Policy.Outbounds.Block {
			return fmt.Errorf("dns.tag must be distinct from all outbound tags")
		}
	}
	return nil
}
