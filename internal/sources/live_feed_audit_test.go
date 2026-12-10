package sources

import (
	"crypto/sha256"
	"io"
	"os"
	"sort"
	"strings"
	"testing"

	"golang.org/x/net/publicsuffix"
)

type parentCoverage struct {
	Domain  string
	Covered int
}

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
	hasher := sha256.New()
	parsed, err := ParseDomainListWithOptions(io.TeeReader(file, hasher), ParseOptions{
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

	singleLabel, publicSuffixes, parentCovered, topParents := auditDomainCoverage(parsed.Domains)
	t.Logf("Feed SHA-256: %x", hasher.Sum(nil))
	t.Logf("Go parser live-feed audit passed: input=%d unique=%d duplicates=%d rejected=%d (%.4f%%); caps=%d/%.4f%%",
		stats.InputEntries, stats.UniqueEntries, stats.Duplicates, stats.RejectedEntries,
		rejectedPercent, maxInvalidEntries, maxInvalidPercent)
	t.Logf("Domain-rule quality indicators: single-label=%d public-suffix=%d entries covered by a parent rule=%d",
		singleLabel, len(publicSuffixes), parentCovered)
	if len(publicSuffixes) > 0 || singleLabel > 0 {
		// This workflow is a read-only source audit, not an admission gate. Keep
		// the feed disabled and report counts only; never publish raw feed entries.
		t.Logf("REVIEW REQUIRED: candidate remains disabled (single-label=%d, public-suffix=%d); no feed values are emitted",
			singleLabel, len(publicSuffixes))
	} else {
		t.Log("Domain-scope review: no single-label or public-suffix entries detected")
	}
	t.Logf("Parent-coverage indicator: %d child entries covered by an existing parent rule across %d parent rules; names suppressed",
		parentCovered, len(topParents))
}

// auditDomainCoverage reports entries that could create unusually broad Xray
// domain matches, plus child entries already covered by an ancestor rule.
// It deliberately reports rather than filters: the feed remains disabled until
// the findings are reviewed and a source-specific policy is approved.
func auditDomainCoverage(domains []string) (singleLabel int, publicSuffixes []string, parentCovered int, topParents []parentCoverage) {
	set := make(map[string]struct{}, len(domains))
	for _, domain := range domains {
		set[domain] = struct{}{}
	}
	coverage := make(map[string]int)
	for _, domain := range domains {
		if !strings.Contains(domain, ".") {
			singleLabel++
		}
		if strings.Contains(domain, ".") {
			suffix, _ := publicsuffix.PublicSuffix(domain)
			if domain == suffix {
				publicSuffixes = append(publicSuffixes, domain)
			}
		}
		for i := strings.IndexByte(domain, '.'); i >= 0; {
			ancestor := domain[i+1:]
			if _, exists := set[ancestor]; exists {
				parentCovered++
				coverage[ancestor]++
				break
			}
			next := strings.IndexByte(ancestor, '.')
			if next < 0 {
				break
			}
			i += next + 1
		}
	}
	sort.Strings(publicSuffixes)
	for domain, count := range coverage {
		topParents = append(topParents, parentCoverage{Domain: domain, Covered: count})
	}
	sort.Slice(topParents, func(i, j int) bool {
		if topParents[i].Covered == topParents[j].Covered {
			return topParents[i].Domain < topParents[j].Domain
		}
		return topParents[i].Covered > topParents[j].Covered
	})
	if len(topParents) > 10 {
		topParents = topParents[:10]
	}
	return singleLabel, publicSuffixes, parentCovered, topParents
}
