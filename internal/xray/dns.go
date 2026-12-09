package xray

import (
	"strings"

	"github.com/ZelleoO/RouteWeaver/internal/config"
)

type DNSConfig struct {
	Servers []DNSConfigServer `json:"servers"`
	Tag string `json:"tag"`
	QueryStrategy string `json:"queryStrategy,omitempty"`
	DisableCache bool `json:"disableCache,omitempty"`
	DisableFallback bool `json:"disableFallback,omitempty"`
	DisableFallbackIfMatch bool `json:"disableFallbackIfMatch,omitempty"`
	EnableParallelQuery bool `json:"enableParallelQuery,omitempty"`
}

type DNSConfigServer struct {
	Address string `json:"address"`
	Port int `json:"port,omitempty"`
	Domains []string `json:"domains,omitempty"`
	SkipFallback bool `json:"skipFallback,omitempty"`
	TimeoutMS int `json:"timeoutMs,omitempty"`
	QueryStrategy string `json:"queryStrategy,omitempty"`
}

func GenerateDNS(policy config.DNSPolicy) DNSConfig {
	result:=DNSConfig{
		Tag:policy.Tag, QueryStrategy:policy.QueryStrategy,
		DisableCache:policy.DisableCache, DisableFallback:policy.DisableFallback,
		DisableFallbackIfMatch:policy.DisableFallbackIfMatch,
		EnableParallelQuery:policy.EnableParallelQuery,
		Servers:make([]DNSConfigServer,0,len(policy.Servers)),
	}
	if result.QueryStrategy=="" { result.QueryStrategy="UseIP" }
	for _,server:=range policy.Servers {
		port:=server.Port
		if port==0 && !strings.Contains(server.Address,"://") { port=53 }
		result.Servers=append(result.Servers,DNSConfigServer{
			Address:server.Address, Port:port, Domains:append([]string(nil),server.Domains...),
			SkipFallback:server.SkipFallback, TimeoutMS:server.TimeoutMS, QueryStrategy:server.QueryStrategy,
		})
	}
	return result
}
