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
package config

import (
	"strings"
	"testing"
)

func TestDNSPolicyAcceptsRoutedUpstreams(t *testing.T) {
	policy := DNSPolicy{Route:"vpn", Tag:"routeweaver-dns", QueryStrategy:"UseIP", Servers:[]DNSServer{
		{Address:"1.1.1.1"},
		{Address:"tcp://1.1.1.1:53"},
		{Address:"tls://1.1.1.1:853"},
		{Address:"https://1.1.1.1/dns-query", TimeoutMS:4000},
	}}
	if err:=policy.Validate(); err!=nil { t.Fatalf("valid DNS policy rejected: %v",err) }
}

func TestDNSPolicyRejectsDoQAndHostnameBootstrap(t *testing.T) {
	cases:=[]struct{name,address,want string}{
		{"DoQ local bypass","quic+local://dns.example","DoQ"},
		{"remote QUIC scheme","quic://1.1.1.1","DoQ"},
		{"hostname bootstrap","https://dns.example/dns-query","IP literal"},
		{"unsupported scheme","ftp://1.1.1.1","unsupported"},
		{"missing DoH path","https://1.1.1.1","path"},
	}
	for _,tc:=range cases { t.Run(tc.name,func(t *testing.T){
		p:=DNSPolicy{Route:"vpn",Tag:"routeweaver-dns",Servers:[]DNSServer{{Address:tc.address}}}
		err:=p.Validate()
		if err==nil || !strings.Contains(err.Error(),tc.want) { t.Fatalf("expected %q error, got %v",tc.want,err) }
	})}
}

func TestDNSPolicyRejectsInvalidRouteTagAndTimeout(t *testing.T) {
	base:=DNSPolicy{Route:"vpn",Tag:"routeweaver-dns",Servers:[]DNSServer{{Address:"1.1.1.1"}}}
	cases:=[]struct{name string; mutate func(*DNSPolicy)}{
		{"route",func(p *DNSPolicy){p.Route="auto"}},
		{"tag",func(p *DNSPolicy){p.Tag="bad tag"}},
		{"timeout",func(p *DNSPolicy){p.Servers[0].TimeoutMS=50}},
		{"query strategy",func(p *DNSPolicy){p.QueryStrategy="UseRandom"}},
	}
	for _,tc:=range cases { t.Run(tc.name,func(t *testing.T){
		p:=base; p.Servers=append([]DNSServer(nil),base.Servers...); tc.mutate(&p)
		if err:=p.Validate(); err==nil { t.Fatal("expected invalid DNS policy rejection") }
	})}
}
