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

func TestDecodePolicyAllowsPrivateBlockAction(t *testing.T) {
	input := strings.Replace(validPolicy, "  default_action: \"direct\"\n", "  default_action: \"direct\"\n  private_action: \"block\"\n", 1)
	input = strings.Replace(input, "category: \"private\"\n      action: \"direct\"", "category: \"private\"\n      action: \"block\"", 1)
	got, err := DecodePolicy(strings.NewReader(input))
	if err != nil { t.Fatalf("valid server-side private BLOCK policy rejected: %v", err) }
	if got.Policy.PrivateAction != "block" { t.Fatalf("private_action = %q, want block", got.Policy.PrivateAction) }
}

func TestDecodePolicyRejectsInvalidPrivateAction(t *testing.T) {
	input := strings.Replace(validPolicy, "  default_action: \"direct\"\n", "  default_action: \"direct\"\n  private_action: \"vpn\"\n", 1)
	if _, err := DecodePolicy(strings.NewReader(input)); err == nil || !strings.Contains(err.Error(), "private_action") {
		t.Fatalf("expected invalid private_action rejection, got %v", err)
	}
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

func TestDecodePolicyDNSPolicy(t *testing.T) {
	input := validPolicy + "\ndns:\n  route: vpn\n  tag: routeweaver-dns\n  query_strategy: UseIP\n  servers:\n    - address: \"https://1.1.1.1/dns-query\"\n      timeout_ms: 4000\n"
	got, err := DecodePolicy(strings.NewReader(input))
	if err != nil { t.Fatalf("valid DNS policy rejected: %v", err) }
	if got.DNS == nil || got.DNS.Route != "vpn" || got.DNS.Tag != "routeweaver-dns" { t.Fatalf("unexpected DNS policy: %+v", got.DNS) }
}

func TestDecodePolicyRejectsDoQThatBypassesRouting(t *testing.T) {
	input := validPolicy + "\ndns:\n  route: vpn\n  tag: routeweaver-dns\n  servers:\n    - address: \"quic+local://dns.example\"\n"
	if _, err := DecodePolicy(strings.NewReader(input)); err == nil || !strings.Contains(err.Error(), "DoQ is not supported") {
		t.Fatalf("expected routed DoQ rejection, got %v", err)
	}
}

 
func TestDecodePolicyRejectsDoTUnsupportedByXray(t *testing.T) {
	input := validPolicy + "\ndns:\n  route: vpn\n  tag: routeweaver-dns\n  servers:\n    - address: \"tls://1.1.1.1:853\"\n"
	if _, err := DecodePolicy(strings.NewReader(input)); err == nil || !strings.Contains(err.Error(), "unsupported DNS upstream scheme") {
		t.Fatalf("expected unsupported DoT scheme rejection, got %v", err)
	}
}

func TestDecodePolicyRejectsReservedDNSAPITag(t *testing.T) {
	input := validPolicy + "\ndns:\n  route: vpn\n  tag: api\n  servers:\n    - address: \"1.1.1.1\"\n"
	if _, err := DecodePolicy(strings.NewReader(input)); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("expected reserved DNS tag rejection, got %v", err)
	}
}
