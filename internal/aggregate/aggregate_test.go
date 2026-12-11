package aggregate

import (
	"net/netip"
	"testing"

	"github.com/ZelleoO/RouteWeaver/internal/sources"
	"github.com/ZelleoO/RouteWeaver/internal/routing"
)

func TestBuildDeduplicatesAndSortsWithoutConflicts(t *testing.T) {
	commercialUseAllowed, shareAlike := true, false
	result, err := Build([]SourceData{
		{SourceID: "feed-a", Category: "blocked-domains", Format: "domain-list", URL: "https://example.org/feed.txt", UpdatedAt: "2026-12-08T10:00:00Z", RawSHA256: "abc123", LicenseName: "CC0-1.0", LicenseEvidence: &LicenseEvidenceInfo{Type: "explicit-data-license", URL: "https://example.org/data-license", Scope: "feed-data", ReviewedAt: "2026-12-09"}, Attribution: "Example source authors", AttributionRequired: true, RedistributionAllowed: true, CommercialUseAllowed: &commercialUseAllowed, ShareAlike: &shareAlike, Parsed: sources.ParsedList{Domains: []string{"z.example", "a.example", "a.example"}}},
		{SourceID: "feed-b", Category: "blocked-ipv4", Parsed: sources.ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}},
	})
	if err != nil { t.Fatal(err) }
	if !result.CanPublish || len(result.Conflicts) != 0 { t.Fatalf("unexpected conflicts: %+v", result.Conflicts) }
	if len(result.Sources) != 2 || result.Sources[0].SourceID != "feed-a" || result.Sources[0].RawSHA256 != "abc123" || result.Sources[0].LicenseName != "CC0-1.0" || result.Sources[0].Attribution != "Example source authors" || !result.Sources[0].AttributionRequired || !result.Sources[0].RedistributionAllowed || result.Sources[0].CommercialUseAllowed == nil || !*result.Sources[0].CommercialUseAllowed || result.Sources[0].ShareAlike == nil || *result.Sources[0].ShareAlike || result.Sources[0].LicenseEvidence == nil || result.Sources[0].LicenseEvidence.Scope != "feed-data" { t.Fatalf("source provenance missing: %+v", result.Sources) }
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

func TestManualOverrideResolvesExternalSourceConflictByPolicyPriority(t *testing.T) {
	result, err := Build([]SourceData{
		{SourceID: "feed-geo", Category: "blocked-domains", Parsed: sources.ParsedList{Domains: []string{"example.org"}}},
		{SourceID: "manual-force-direct", Category: "force-direct", Manual: true, Parsed: sources.ParsedList{Domains: []string{"example.org"}}},
	})
	if err != nil { t.Fatal(err) }
	if !result.CanPublish || len(result.Conflicts) != 1 || !result.Conflicts[0].Resolved {
		t.Fatalf("expected a resolved manual conflict, got %+v", result)
	}
	if result.Conflicts[0].WinnerCategory != "force-direct" {
		t.Fatalf("unexpected winning category: %+v", result.Conflicts[0])
	}
}

func TestManualForceVPNHasPriorityOverForceDirect(t *testing.T) {
	result, err := Build([]SourceData{
		{SourceID: "manual-force-vpn", Category: "force-vpn", Manual: true, Parsed: sources.ParsedList{Domains: []string{"example.org"}}},
		{SourceID: "feed-force-direct", Category: "force-direct", Parsed: sources.ParsedList{Domains: []string{"example.org"}}},
	})
	if err != nil { t.Fatal(err) }
	if !result.CanPublish || len(result.Conflicts) != 1 || result.Conflicts[0].WinnerCategory != "force-vpn" {
		t.Fatalf("policy priority was not applied: %+v", result)
	}
}

func TestFromManualOverrides(t *testing.T) {
	policy := routing.Policy{
		BlockedDomains: []string{"deny.example"},
		ForceVPNDomains: []string{"vpn.example"},
		ForceDirectDomains: []string{"direct.example"},
		GeoBlockedDomains: []string{"geo.example"},
		GeoBlockedPrefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("2001:db8::/32")},
	}
	inputs := FromManualOverrides(policy)
	if len(inputs) != 6 { t.Fatalf("got %d manual inputs, want 6", len(inputs)) }
	for _, input := range inputs {
		if !input.Manual || !input.RedistributionAllowed || input.LicenseName != "LOCAL-ADMIN" {
			t.Fatalf("manual source metadata missing: %+v", input)
		}
	}
}

func TestBuildMarksLocalOnlyFeedAsNotRedistributable(t *testing.T) {
	result, err := Build([]SourceData{{
		SourceID: "local-only-feed",
		Category: "blocked-domains",
		Format: "domain-list",
		URL: "https://example.org/feed.txt",
		LicenseName: "Local-use-only",
		LocalUseAllowed: true,
		LocalUseEvidence: &LicenseEvidenceInfo{Type: "written-permission", URL: "https://example.org/terms", Scope: "feed-data-local-use", ReviewedAt: "2026-12-11"},
		RedistributionAllowed: false,
		Parsed: sources.ParsedList{Domains: []string{"example.org"}},
	}})
	if err != nil { t.Fatal(err) }
	if !result.CanPublish {
		t.Fatal("conflict-free local-only feed should remain buildable")
	}
	if result.CanRedistribute {
		t.Fatal("local-only feed must not be marked redistributable")
	}
	if len(result.Sources) != 1 || !result.Sources[0].LocalUseAllowed || result.Sources[0].LocalUseEvidence == nil {
		t.Fatalf("local-use evidence was not preserved: %+v", result.Sources)
	}
}
