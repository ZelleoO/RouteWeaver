package routing

import (
	"testing"

	"github.com/ZelleoO/RouteWeaver/internal/config"
)

func TestParseConfiguredPrivate(t *testing.T) {
	got, err := parseConfiguredPrivate(config.PrivateNetworks{
		IPv4: []string{"10.0.0.0/8"},
		IPv6: []string{"fc00::/7"},
	})
	if err != nil { t.Fatal(err) }
	if len(got) != 2 { t.Fatalf("got %d prefixes, want 2", len(got)) }
}

func TestParseConfiguredPrivateRejectsInvalidPrefix(t *testing.T) {
	_, err := parseConfiguredPrivate(config.PrivateNetworks{IPv4: []string{"not-a-cidr"}})
	if err == nil { t.Fatal("expected invalid CIDR error") }
}
