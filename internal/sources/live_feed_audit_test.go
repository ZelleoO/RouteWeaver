package sources

import (
	"os"
	"strconv"
	"testing"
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
	t.Logf("Go parser live-feed audit passed: input=%s unique=%d duplicates=%d rejected=%d (%.4f%%); caps=%d/%.4f%%",
		strconv.Itoa(stats.InputEntries), stats.UniqueEntries, stats.Duplicates,
		stats.RejectedEntries, rejectedPercent, maxInvalidEntries, maxInvalidPercent)
}
