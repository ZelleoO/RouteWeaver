package sources

import (
	"strings"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/config"
)

func TestValidateParsedCategory(t *testing.T) {
	tests := []struct {
		name     string
		category string
		parsed   ParsedList
		wantErr  bool
	}{
		{"domain category", "blocked-domains", ParsedList{Domains: []string{"example.org"}}, false},
		{"domain category rejects IP", "blocked-domains", ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}, true},
		{"IPv4 category", "blocked-ipv4", ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}, false},
		{"IPv4 rejects IPv6", "blocked-ipv4", ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8::/32")}}, true},
		{"IPv6 category", "blocked-ipv6", ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("2001:db8::/32")}}, false},
		{"IPv6 rejects IPv4", "blocked-ipv6", ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}, true},
		{"manual category accepts mixed", "force-vpn", ParsedList{Domains: []string{"example.org"}, Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}, false},
		{"unknown category", "video-services", ParsedList{}, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateParsedCategory(test.category, test.parsed)
			if (err != nil) != test.wantErr {
				t.Fatalf("validateParsedCategory() error = %v, wantErr %t", err, test.wantErr)
			}
		})
	}
}

func TestValidateSourceQualityMinimumEntries(t *testing.T) {
	source := config.Source{ID: "feed-one", MinEntries: 3}
	parsed := ParsedList{Domains: []string{"a.example", "b.example"}, Stats: ParseStats{InputEntries: 2, UniqueEntries: 2}}
	if err := validateSourceQuality(t.TempDir(), source, parsed); err == nil || !strings.Contains(err.Error(), "below min_entries") {
		t.Fatalf("expected minimum-entry quality failure, got %v", err)
	}
}

func TestValidateSourceQualityRejectsSuddenChange(t *testing.T) {
	root := t.TempDir()
	parsed := ParsedList{
		Domains: []string{"a.example", "b.example", "c.example", "d.example"},
		Stats: ParseStats{InputEntries: 4, UniqueEntries: 4},
	}
	snapshot := SavedSnapshot{Metadata: SnapshotMetadata{
		Downloaded: time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC),
		SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}}
	if err := SaveSourceState(root, "feed-one", "blocked-domains", "domain-list", snapshot, parsed); err != nil {
		t.Fatal(err)
	}
	source := config.Source{ID: "feed-one", MaxChangePercent: 25}
	current := ParsedList{Domains: []string{"a.example"}, Stats: ParseStats{InputEntries: 1, UniqueEntries: 1}}
	if err := validateSourceQuality(root, source, current); err == nil || !strings.Contains(err.Error(), "exceeding max_change_percent") {
		t.Fatalf("expected sudden-change rejection, got %v", err)
	}
}

func TestValidateSourceQualityAcceptsChangeWithinThreshold(t *testing.T) {
	root := t.TempDir()
	parsed := ParsedList{
		Domains: []string{"a.example", "b.example", "c.example", "d.example"},
		Stats: ParseStats{InputEntries: 4, UniqueEntries: 4},
	}
	snapshot := SavedSnapshot{Metadata: SnapshotMetadata{
		Downloaded: time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC),
		SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}}
	if err := SaveSourceState(root, "feed-one", "blocked-domains", "domain-list", snapshot, parsed); err != nil {
		t.Fatal(err)
	}
	source := config.Source{ID: "feed-one", MaxChangePercent: 75}
	current := ParsedList{Domains: []string{"a.example", "b.example", "c.example"}, Stats: ParseStats{InputEntries: 3, UniqueEntries: 3}}
	if err := validateSourceQuality(root, source, current); err != nil {
		t.Fatalf("change within threshold should pass: %v", err)
	}
}

func TestValidateSourceQualityRejectsCorruptBaseline(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state", "sources")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "feed-one.json"), []byte("{broken"), 0o640); err != nil {
		t.Fatal(err)
	}
	source := config.Source{ID: "feed-one", MaxChangePercent: 50}
	current := ParsedList{Domains: []string{"a.example"}, Stats: ParseStats{InputEntries: 1, UniqueEntries: 1}}
	if err := validateSourceQuality(root, source, current); err == nil || !strings.Contains(err.Error(), "previous quality baseline") {
		t.Fatalf("expected corrupt baseline to fail closed, got %v", err)
	}
}


func TestValidateSourceQualityAllowsFirstIngestionWithoutBaseline(t *testing.T) {
	root := t.TempDir()
	source := config.Source{ID: "feed-first-run", MaxChangePercent: 50, MinEntries: 1}
	current := ParsedList{
		Domains: []string{"first.example", "second.example"},
		Stats: ParseStats{InputEntries: 2, UniqueEntries: 2},
	}
	if err := validateSourceQuality(root, source, current); err != nil {
		t.Fatalf("first ingestion should not require a previous baseline: %v", err)
	}
}


func TestValidateParsedCategoryRejectsPublicSuffixDomainRules(t *testing.T) {
	parsed := ParsedList{Domains: []string{"example.org", "pages.dev"}}
	err := validateParsedCategory("blocked-domains", parsed)
	if err == nil || !strings.Contains(err.Error(), "public-suffix") {
		t.Fatalf("expected public suffix rule to be rejected, got %v", err)
	}
}

func TestValidateParsedCategoryRejectsSingleLabelDomainRules(t *testing.T) {
	parsed := ParsedList{Domains: []string{"example.org", "localhost"}}
	err := validateParsedCategory("blocked-domains", parsed)
	if err == nil || !strings.Contains(err.Error(), "single-label") {
		t.Fatalf("expected single-label rule to be rejected, got %v", err)
	}
}

func TestValidateParsedCategoryAllowsOrdinaryRegistrableDomains(t *testing.T) {
	parsed := ParsedList{Domains: []string{"example.org", "sub.example.com", "service.co.uk"}}
	if err := validateParsedCategory("blocked-domains", parsed); err != nil {
		t.Fatalf("ordinary registrable domains should pass: %v", err)
	}
}
