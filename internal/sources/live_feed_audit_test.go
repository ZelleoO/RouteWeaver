package sources

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/net/publicsuffix"
)

// TestAntifilterLiveFeedParser is enabled only in the dedicated read-only CI
// audit job. The downloaded feed stays on the ephemeral runner and is never
// attached to test artifacts or written into the repository.
func TestAntifilterLiveFeedParser(t *testing.T) {
	path := os.Getenv("ROUTEWEAVER_ANTIFILTER_FEED_PATH")
	if path == "" {
		t.Skip("live feed audit is enabled only when ROUTEWEAVER_ANTIFILTER_FEED_PATH is set")
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open ephemeral Antifilter feed: %v", err)
	}
	defer file.Close()

	const (
		maxInvalidEntries = 2500
		maxInvalidPercent = 0.2
		minUniqueEntries  = 1_000_000
	)
	parsed, err := ParseDomainListWithOptions(file, ParseOptions{
		InvalidEntries:    "skip",
		MaxInvalidEntries: maxInvalidEntries,
		MaxInvalidPercent: maxInvalidPercent,
	})
	if err != nil {
		t.Fatalf("Go parser rejected live feed: %v", err)
	}
	stats := parsed.Stats
	if stats.UniqueEntries < minUniqueEntries {
		t.Fatalf("unique domains %d below safety floor %d", stats.UniqueEntries, minUniqueEntries)
	}
	if stats.RejectedEntries > maxInvalidEntries {
		t.Fatalf("rejected entries %d exceed cap %d", stats.RejectedEntries, maxInvalidEntries)
	}
	if stats.InputEntries == 0 {
		t.Fatal("parser reported zero input entries")
	}
	rejectedPercent := float64(stats.RejectedEntries) / float64(stats.InputEntries) * 100
	if rejectedPercent > maxInvalidPercent {
		t.Fatalf("rejected rate %.4f%% exceeds cap %.4f%%", rejectedPercent, maxInvalidPercent)
	}
	if stats.InputEntries != stats.UniqueEntries+stats.Duplicates+stats.RejectedEntries {
		t.Fatalf("inconsistent parser accounting: input=%d unique=%d duplicates=%d rejected=%d",
			stats.InputEntries, stats.UniqueEntries, stats.Duplicates, stats.RejectedEntries)
	}

	singleLabel, publicSuffixRules, parentCovered := auditDomainCoverage(parsed.Domains)
	t.Logf("Go parser live-feed audit passed: input=%d unique=%d duplicates=%d rejected=%d (%.4f%%); caps=%d/%.4f%%",
		stats.InputEntries, stats.UniqueEntries, stats.Duplicates, stats.RejectedEntries,
		rejectedPercent, maxInvalidEntries, maxInvalidPercent)
	t.Logf("Domain-rule quality indicators: single-label=%d public-suffix=%d entries covered by a parent rule=%d",
		singleLabel, publicSuffixRules, parentCovered)
}

// auditDomainCoverage reports entries that could create unusually broad Xray
// domain matches, plus child entries already covered by an ancestor rule.
// It deliberately reports rather than filters: the feed remains disabled until
// the findings are reviewed and a source-specific policy is approved.
func auditDomainCoverage(domains []string) (singleLabel, publicSuffixRules, parentCovered int) {
	set := make(map[string]struct{}, len(domains))
	for _, domain := range domains {
		set[domain] = struct{}{}
	}
	for _, domain := range domains {
		if !strings.Contains(domain, ".") {
			singleLabel++
		}
		suffix, _ := publicsuffix.PublicSuffix(domain)
		if domain == suffix {
			publicSuffixRules++
		}
		for i := strings.IndexByte(domain, '.'); i >= 0; {
			ancestor := domain[i+1:]
			if _, exists := set[ancestor]; exists {
				parentCovered++
				break
			}
			next := strings.IndexByte(ancestor, '.')
			if next < 0 {
				break
			}
			i += next + 1
		}
	}
	return singleLabel, publicSuffixRules, parentCovered
}
