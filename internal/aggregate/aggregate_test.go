package aggregate

import (
	"net/netip"
	"testing"

	"github.com/ZelleoO/RouteWeaver/internal/sources"
)

func TestBuildDeduplicatesAndSortsWithoutConflicts(t *testing.T) {
	result, err := Build([]SourceData{
		{SourceID: "feed-a", Category: "blocked-domains", Parsed: sources.ParsedList{Domains: []string{"z.example", "a.example", "a.example"}}},
		{SourceID: "feed-b", Category: "blocked-ipv4", Parsed: sources.ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}},
	})
	if err != nil { t.Fatal(err) }
	if !result.CanPublish || len(result.Conflicts) != 0 { t.Fatalf("unexpected conflicts: %+v", result.Conflicts) }
	if len(result.Domains["blocked-domains"]) != 2 || result.Domains["blocked-domains"][0] != "a.example" {
		t.Fatalf("unexpected domain aggregation: %#v", result.Domains)
	}
}

func TestBuildDetectsExactDomainCategoryConflict(t *testing.T) {
	result, err := Build([]SourceData{
		{SourceID: "geo", Category: "blocked-domains", Parsed: sources.ParsedList{Domains: []string{"example.org"}}},
		{SourceID: "manual", Category: "force-direct", Parsed: sources.ParsedList{Domains: []string{"example.org"}}},
	})
	if err != nil { t.Fatal(err) }
	if result.CanPublish || len(result.Conflicts) != 1 { t.Fatalf("expected one blocking conflict, got %+v", result) }
}

func TestBuildDetectsDomainSuffixOverlap(t *testing.T) {
	result, err := Build([]SourceData{
		{SourceID: "vpn", Category: "force-vpn", Parsed: sources.ParsedList{Domains: []string{"example.org"}}},
		{SourceID: "direct", Category: "force-direct", Parsed: sources.ParsedList{Domains: []string{"video.example.org"}}},
	})
	if err != nil { t.Fatal(err) }
	if result.CanPublish || len(result.Conflicts) != 1 { t.Fatalf("expected suffix conflict, got %+v", result) }
}

func TestBuildDetectsOverlappingIPPrefixes(t *testing.T) {
	result, err := Build([]SourceData{
		{SourceID: "geo", Category: "blocked-ipv4", Parsed: sources.ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}},
		{SourceID: "manual", Category: "force-vpn", Parsed: sources.ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.128/25")}}},
	})
	if err != nil { t.Fatal(err) }
	if result.CanPublish || len(result.Conflicts) != 1 { t.Fatalf("expected overlapping prefix conflict, got %+v", result) }
}

func TestBuildRejectsUnsupportedCategory(t *testing.T) {
	_, err := Build([]SourceData{{SourceID: "feed", Category: "video-services"}})
	if err == nil { t.Fatal("expected unsupported category error") }
}
