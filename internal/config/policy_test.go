package config

import (
	"strings"
	"testing"
)

const validPolicy = `schema_version: "1.0"
policy:
  name: "default"
  outbounds:
    direct: "direct"
    vpn: "proxy-out"
    block: "block"
  default_action: "direct"
  precedence:
    - category: "blocked"
      action: "block"
      protected: true
    - category: "private"
      action: "direct"
      protected: true
    - category: "force-vpn"
      action: "vpn"
    - category: "force-direct"
      action: "direct"
    - category: "blocked-domains"
      action: "vpn"
    - category: "blocked-ipv4"
      action: "vpn"
    - category: "blocked-ipv6"
      action: "vpn"
private_networks:
  ipv4: ["10.0.0.0/8", "192.168.0.0/16"]
  ipv6: ["::1/128", "fc00::/7"]
`

func TestDecodePolicy(t *testing.T) {
	got, err := DecodePolicy(strings.NewReader(validPolicy))
	if err != nil { t.Fatal(err) }
	if got.Policy.Outbounds.VPN != "proxy-out" { t.Fatalf("unexpected VPN tag: %q", got.Policy.Outbounds.VPN) }
	if len(got.Policy.Precedence) != 7 { t.Fatalf("unexpected precedence length: %d", len(got.Policy.Precedence)) }
}

func TestDecodePolicyRejectsUnknownField(t *testing.T) {
	input := strings.Replace(validPolicy, "name: \"default\"", "name: \"default\"\n  typo_field: true", 1)
	if _, err := DecodePolicy(strings.NewReader(input)); err == nil { t.Fatal("expected unknown field error") }
}

func TestDecodePolicyRejectsWrongPrecedence(t *testing.T) {
	input := strings.Replace(validPolicy, "category: \"force-vpn\"", "category: \"force-direct\"", 1)
	if _, err := DecodePolicy(strings.NewReader(input)); err == nil { t.Fatal("expected precedence validation error") }
}

func TestDecodePolicyRejectsDuplicateOutboundTags(t *testing.T) {
	input := strings.Replace(validPolicy, "vpn: \"proxy-out\"", "vpn: \"direct\"", 1)
	if _, err := DecodePolicy(strings.NewReader(input)); err == nil { t.Fatal("expected duplicate tag error") }
}

func TestDecodePolicyRejectsMultipleDocuments(t *testing.T) {
	if _, err := DecodePolicy(strings.NewReader(validPolicy + "\n---\nother: document\n")); err == nil { t.Fatal("expected multiple document error") }
}
