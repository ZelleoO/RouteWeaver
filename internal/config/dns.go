package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type DNSPolicy struct {
	Route string `yaml:"route"`
	Tag string `yaml:"tag"`
	QueryStrategy string `yaml:"query_strategy,omitempty"`
	DisableCache bool `yaml:"disable_cache,omitempty"`
	DisableFallback bool `yaml:"disable_fallback,omitempty"`
	DisableFallbackIfMatch bool `yaml:"disable_fallback_if_match,omitempty"`
	EnableParallelQuery bool `yaml:"enable_parallel_query,omitempty"`
	ReplaceExisting bool `yaml:"replace_existing,omitempty"`
	Servers []DNSServer `yaml:"servers"`
}

type DNSServer struct {
	Address string `yaml:"address"`
	Port int `yaml:"port,omitempty"`
	Domains []string `yaml:"domains,omitempty"`
	SkipFallback bool `yaml:"skip_fallback,omitempty"`
	TimeoutMS int `yaml:"timeout_ms,omitempty"`
	QueryStrategy string `yaml:"query_strategy,omitempty"`
}

var dnsTagPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func (p DNSPolicy) Validate() error {
	if p.Route != "vpn" && p.Route != "direct" { return fmt.Errorf("route must be vpn or direct") }
	if p.Tag == "api" { return fmt.Errorf("tag api is reserved by the 3x-ui internal API inbound") }
	if !dnsTagPattern.MatchString(p.Tag) { return fmt.Errorf("tag must be 1-64 characters using letters, digits, dot, underscore or hyphen") }
	if p.QueryStrategy != "" && !validDNSQueryStrategy(p.QueryStrategy) { return fmt.Errorf("unsupported query_strategy %q", p.QueryStrategy) }
	if len(p.Servers)==0 || len(p.Servers)>8 { return fmt.Errorf("servers must contain between 1 and 8 upstreams") }
	seen:=map[string]bool{}
	for i,server:=range p.Servers {
		if err:=validateDNSAddress(server.Address,server.Port); err!=nil { return fmt.Errorf("servers[%d].address: %w",i,err) }
		if server.TimeoutMS!=0 && (server.TimeoutMS<250 || server.TimeoutMS>30000) { return fmt.Errorf("servers[%d].timeout_ms must be between 250 and 30000",i) }
		if server.QueryStrategy!="" && !validDNSQueryStrategy(server.QueryStrategy) { return fmt.Errorf("servers[%d].query_strategy %q is unsupported",i,server.QueryStrategy) }
		key:=server.Address+"|"+strconv.Itoa(server.Port)
		if seen[key] { return fmt.Errorf("servers contains duplicate upstream %q",server.Address) }
		seen[key]=true
		for j,selector:=range server.Domains {
			if selector=="" || len(selector)>255 || strings.ContainsAny(selector," \t\r\n") { return fmt.Errorf("servers[%d].domains[%d] is empty, too long or contains whitespace",i,j) }
			if strings.ContainsRune(selector,0) { return fmt.Errorf("servers[%d].domains[%d] contains a NUL byte",i,j) }
			if strings.HasPrefix(selector,"geosite:") && strings.TrimPrefix(selector,"geosite:")=="" { return fmt.Errorf("servers[%d].domains[%d] has an empty geosite category",i,j) }
		}
	}
	return nil
}

func validDNSQueryStrategy(value string) bool {
	switch value { case "UseIP","UseIPv4","UseIPv6","UseSystem": return true; default: return false }
}

func validateDNSAddress(address string, port int) error {
	if address=="" { return fmt.Errorf("address is required") }
	if port<0 || port>65535 { return fmt.Errorf("port must be between 1 and 65535 when set") }
	if strings.HasPrefix(address,"quic://") || strings.HasPrefix(address,"quic+local://") {
		return fmt.Errorf("DoQ is not supported in routed DNS policy: Xray quic+local mode bypasses the routing system; use DoH, TCP or UDP")
	}
	if strings.Contains(address, "://") {
		u,err:=url.Parse(address)
		if err!=nil { return fmt.Errorf("invalid upstream URL: %w",err) }
		switch u.Scheme {
		case "tcp":
			if u.User!=nil || u.Host=="" || u.Path!="" || u.RawQuery!="" || u.Fragment!="" || u.Port()=="" { return fmt.Errorf("%s upstream must contain an IP literal and explicit port",u.Scheme) }
			if port!=0 { return fmt.Errorf("port must be encoded in the %s URL, not set separately",u.Scheme) }
		case "https":
			if u.User!=nil || u.Host=="" || u.Path=="" || u.RawQuery!="" || u.Fragment!="" { return fmt.Errorf("DoH upstream must contain an IP literal and a path, without credentials, query or fragment") }
			if port!=0 { return fmt.Errorf("DoH port must be included in the URL") }
		default:
			return fmt.Errorf("unsupported DNS upstream scheme %q",u.Scheme)
		}
		host:=u.Hostname()
		if _,err:=netip.ParseAddr(host); err!=nil { return fmt.Errorf("upstream host must be an IP literal to avoid bootstrap DNS recursion") }
		if rawPort:=u.Port(); rawPort!="" {
			n,err:=strconv.Atoi(rawPort)
			if err!=nil || n<1 || n>65535 { return fmt.Errorf("upstream URL contains an invalid port") }
		}
		return nil
	}
	if _,err:=netip.ParseAddr(address); err!=nil { return fmt.Errorf("UDP upstream must be an IP literal; use a supported scheme for TCP or DoH") }
	return nil
}
