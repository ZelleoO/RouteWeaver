package sources

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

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


type snyferAuditEnvelope struct {
	Version int64 `json:"version"`
	BuiltAt string `json:"builtAt"`
	Domains []string `json:"domains"`
	Signature string `json:"sig"`
}

type snyferStats struct {
	SourceVersion int64 `json:"sourceVersion"`
	SourceUpdatedAt string `json:"sourceUpdatedAt"`
	Count int `json:"count"`
	License string `json:"license"`
	Attribution string `json:"attribution"`
	SHA256 map[string]string `json:"sha256"`
}

// TestSnyferLiveFeedAudit verifies the upstream Ed25519 envelope and audits
// domain-list quality. It is enabled only in the dedicated read-only CI job;
// no raw feed entries are emitted or committed.
func TestSnyferLiveFeedAudit(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_SNYFER_AUDIT") != "1" {
		t.Skip("live Snyfer audit is enabled only in the dedicated read-only audit job")
	}

	const (
		signedURL = "https://raw.githubusercontent.com/snyfer-official/blocklist/main/signed.json"
		statsURL = "https://raw.githubusercontent.com/snyfer-official/blocklist/main/stats.json"
		publicKeyBase64 = "YVW2zsIyjP805yuyAXLct/s/SX7o57iGxcqYd4QTTLg="
		maxAge = 48 * time.Hour
	)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	signedResponse, err := FetchHTTPS(ctx, signedURL, FetchOptions{Timeout: 30 * time.Second, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatalf("fetch Snyfer signed feed: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(signedResponse.Body, &fields); err != nil {
		t.Fatalf("decode Snyfer signed envelope: %v", err)
	}
	expectedFields := []string{"version", "builtAt", "domains", "sig"}
	if len(fields) != len(expectedFields) {
		t.Fatalf("Snyfer signed envelope field count changed: got %d, want %d", len(fields), len(expectedFields))
	}
	for _, name := range expectedFields {
		if _, ok := fields[name]; !ok {
			t.Fatalf("Snyfer signed envelope is missing field %q", name)
		}
	}

	var envelope snyferAuditEnvelope
	if err := json.Unmarshal(signedResponse.Body, &envelope); err != nil {
		t.Fatalf("decode Snyfer signed envelope fields: %v", err)
	}
	if envelope.Version <= 0 || len(envelope.Domains) < 10_000 || len(envelope.Domains) > 200_000 {
		t.Fatalf("Snyfer signed envelope has unexpected version/count: version=%d count=%d", envelope.Version, len(envelope.Domains))
	}
	verifiedDomains, verification, err := VerifySnyferSignedFeed(
		signedResponse.Body, publicKeyBase64, maxAge, signedResponse.DownloadedAt,
	)
	if err != nil {
		t.Fatalf("production signed-source verifier rejected live Snyfer feed: %v", err)
	}
	if verification.Version != envelope.Version || len(strings.Split(strings.TrimSpace(string(verifiedDomains)), "\n")) != len(envelope.Domains) {
		t.Fatal("production verifier metadata or derived domain count does not match the envelope")
	}
	t.Logf("Production Ed25519 verifier passed: version=%d builtAt=%s key_sha256=%s",
		verification.Version, verification.BuiltAt.Format(time.RFC3339), verification.KeySHA256)

	statsResponse, err := FetchHTTPS(ctx, statsURL, FetchOptions{Timeout: 30 * time.Second, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatalf("fetch Snyfer stats: %v", err)
	}
	var stats snyferStats
	if err := json.Unmarshal(statsResponse.Body, &stats); err != nil {
		t.Fatalf("decode Snyfer stats: %v", err)
	}
	signedHash := sha256.Sum256(signedResponse.Body)
	domainsText := strings.Join(envelope.Domains, "\n") + "\n"
	domainsHash := sha256.Sum256([]byte(domainsText))
	if stats.SourceVersion != envelope.Version || stats.SourceUpdatedAt != envelope.BuiltAt || stats.Count != len(envelope.Domains) {
		t.Fatal("Snyfer stats metadata does not match the signed envelope")
	}
	if stats.SHA256["signed.json"] != hex.EncodeToString(signedHash[:]) ||
		stats.SHA256["domains.txt"] != hex.EncodeToString(domainsHash[:]) {
		t.Fatal("Snyfer stats checksums do not match signed source content")
	}
	if stats.License != "CC-BY-4.0" || strings.TrimSpace(stats.Attribution) == "" {
		t.Fatal("Snyfer public metadata no longer states the audited CC BY 4.0 license/attribution")
	}

	parsed, err := ParseDomainList(strings.NewReader(domainsText))
	if err != nil {
		t.Fatalf("RouteWeaver production parser rejected Snyfer domain list: %v", err)
	}
	if parsed.Stats.InputEntries != len(envelope.Domains) ||
		parsed.Stats.UniqueEntries != len(envelope.Domains) ||
		parsed.Stats.Duplicates != 0 || parsed.Stats.RejectedEntries != 0 {
		t.Fatalf("RouteWeaver parser accounting mismatch: input=%d unique=%d duplicates=%d rejected=%d",
			parsed.Stats.InputEntries, parsed.Stats.UniqueEntries, parsed.Stats.Duplicates, parsed.Stats.RejectedEntries)
	}
	singleLabel, publicSuffixes, parentCovered, _ := auditDomainCoverage(parsed.Domains)
	t.Logf("Snyfer signed feed verified: version=%d builtAt=%s entries=%d; signed.json sha256=%x; domains.txt sha256=%x",
		envelope.Version, envelope.BuiltAt, len(envelope.Domains), signedHash, domainsHash)
	t.Logf("RouteWeaver parser: input=%d unique=%d duplicates=%d rejected=%d",
		parsed.Stats.InputEntries, parsed.Stats.UniqueEntries, parsed.Stats.Duplicates, parsed.Stats.RejectedEntries)
	t.Logf("Domain quality indicators: single-label=%d public-suffix=%d parent-covered-child-entries=%d",
		singleLabel, len(publicSuffixes), parentCovered)
	if singleLabel > 0 || len(publicSuffixes) > 0 {
		t.Logf("REVIEW REQUIRED: candidate remains disabled; broad-rule indicators are present")
	} else {
		t.Log("Domain-scope review: no single-label or public-suffix entries detected")
	}
	t.Log("Per-domain staleness cannot be established: the signed envelope provides a global builtAt timestamp only")
}
