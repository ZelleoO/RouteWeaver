package sources

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"github.com/ZelleoO/RouteWeaver/internal/config"
)

type IngestResult struct {
	Snapshot SavedSnapshot
	Parsed ParsedList
	Stats ParseStats
	Verification *SignatureMetadata
	UsedPrevious bool
	LastError string
}

// IngestSource fetches and verifies a source before retaining its raw snapshot
// or exposing any bytes to a parser.
func IngestSource(ctx context.Context, root string, source config.Source, settings config.SourceSettings) (IngestResult, error) {
	if !source.Enabled {
		return IngestResult{}, fmt.Errorf("source %q is disabled", source.ID)
	}
	timeout, err := time.ParseDuration(settings.FetchTimeout)
	if err != nil || timeout <= 0 {
		return IngestResult{}, fmt.Errorf("invalid fetch timeout in source settings")
	}
	if settings.MaxDownloadSizeMB < 1 || settings.MaxDownloadSizeMB > 100 {
		return IngestResult{}, fmt.Errorf("max_download_size_mb must be between 1 and 100")
	}
	fetched, err := FetchHTTPS(ctx, source.URL, FetchOptions{
		Timeout: timeout, MaxBytes: int64(settings.MaxDownloadSizeMB) << 20,
	})
	if err != nil {
		return IngestResult{}, err
	}
	return ingestFetchedSource(root, source, fetched)
}

// ingestFetchedSource is separated from network I/O so signature and rollback
// failure paths can be tested deterministically without a live HTTP endpoint.
func ingestFetchedSource(root string, source config.Source, fetched FetchResult) (IngestResult, error) {
	previous, stateErr := LoadSourceState(root, source.ID)
	hasPrevious := stateErr == nil
	if stateErr != nil && !errors.Is(stateErr, os.ErrNotExist) {
		return IngestResult{}, fmt.Errorf("load previous source trust baseline: %w", stateErr)
	}
	if hasPrevious {
		if err := validateCachedSignedSourceIntegrity(root, source, previous); err != nil {
			return IngestResult{}, fmt.Errorf("validate previous source trust baseline: %w", err)
		}
	}

	parseBody := fetched.Body
	if source.Signature != nil {
		if !source.Signature.RollbackProtection {
			return IngestResult{}, fmt.Errorf("source %q signed ingestion requires rollback_protection: true", source.ID)
		}
		maxAge, err := time.ParseDuration(source.Signature.MaxAge)
		if err != nil || maxAge <= 0 {
			return IngestResult{}, fmt.Errorf("invalid signature max_age for source %q", source.ID)
		}
		verifiedBody, metadata, err := verifySourceSignature(
			source.Signature.Type, fetched.Body, source.Signature.PublicKey, maxAge, time.Now().UTC(),
		)
		if err != nil {
			return IngestResult{}, fmt.Errorf("verify source %q signature: %w", source.ID, err)
		}
		if hasPrevious {
			switch {
			case metadata.Version < previous.Verification.Version:
				return IngestResult{}, fmt.Errorf("source %q signed version rollback rejected: current %d, stored %d",
					source.ID, metadata.Version, previous.Verification.Version)
			case metadata.Version == previous.Verification.Version &&
				metadata.EnvelopeSHA256 != previous.Verification.EnvelopeSHA256:
				return IngestResult{}, fmt.Errorf("source %q reused signed version %d with different content",
					source.ID, metadata.Version)
			}
		}
		fetched.Verification = &metadata
		parseBody = verifiedBody
	}

	// The snapshot is intentionally written only after signature and rollback
	// checks. It contains the original signed envelope, not derived list bytes.
	snapshot, err := SaveSnapshot(root, source.ID, fetched)
	if err != nil {
		return IngestResult{}, fmt.Errorf("save raw source snapshot: %w", err)
	}

	var parsed ParsedList
	switch source.Format {
	case "domain-list":
		parsed, err = ParseDomainListWithOptions(bytes.NewReader(parseBody), ParseOptions{
			InvalidEntries: source.InvalidEntriesPolicy,
			MaxInvalidEntries: source.MaxInvalidEntries,
			MaxInvalidPercent: source.MaxInvalidPercent,
		})
	case "ip-list":
		parsed, err = ParseIPList(bytes.NewReader(parseBody))
	case "mixed-list":
		parsed, err = ParseMixedList(bytes.NewReader(parseBody))
	default:
		return IngestResult{Snapshot: snapshot}, fmt.Errorf("unsupported source format %q", source.Format)
	}
	if err != nil {
		return IngestResult{Snapshot: snapshot}, fmt.Errorf("parse source %q (raw snapshot saved at %s): %w", source.ID, snapshot.DataPath, err)
	}
	if parsed.Stats.InputEntries == 0 {
		return IngestResult{Snapshot: snapshot}, fmt.Errorf("source %q contains no entries (raw snapshot saved at %s)", source.ID, snapshot.DataPath)
	}
	if err := validateParsedCategory(source.Category, parsed); err != nil {
		return IngestResult{Snapshot: snapshot}, fmt.Errorf("validate source %q (raw snapshot saved at %s): %w", source.ID, snapshot.DataPath, err)
	}
	if err := validateSourceQuality(root, source, parsed); err != nil {
		return IngestResult{Snapshot: snapshot}, fmt.Errorf("quality check failed for source %q (raw snapshot saved at %s): %w", source.ID, snapshot.DataPath, err)
	}
	return IngestResult{Snapshot: snapshot, Parsed: parsed, Stats: parsed.Stats, Verification: fetched.Verification}, nil
}

func validateSourceQuality(root string, source config.Source, current ParsedList) error {
	minimum := source.MinEntries
	if minimum == 0 {
		minimum = 1
	}
	currentCount := current.Stats.UniqueEntries
	if currentCount < minimum {
		return fmt.Errorf("unique entry count %d is below min_entries %d", currentCount, minimum)
	}
	if source.MaxChangePercent <= 0 {
		return nil
	}
	previous, err := LoadSourceState(root, source.ID)
	if err != nil {
		// A missing state means this is the first ingestion. A present but
		// unreadable state is not a safe baseline and must stop publication.
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("load previous quality baseline: %w", err)
	}
	previousCount := previous.Parsed.Stats.UniqueEntries
	if previousCount <= 0 {
		return nil
	}
	change := float64(currentCount-previousCount) / float64(previousCount) * 100
	if change < 0 {
		change = -change
	}
	if change > source.MaxChangePercent {
		return fmt.Errorf("unique entry count changed by %.1f%% (previous %d, current %d), exceeding max_change_percent %.1f%%",
			change, previousCount, currentCount, source.MaxChangePercent)
	}
	return nil
}

func validateParsedCategory(category string, parsed ParsedList) error {
	switch category {
	case "blocked-domains":
		if len(parsed.Prefixes) != 0 {
			return fmt.Errorf("blocked-domains source contains IP/CIDR entries")
		}
		if err := validateBlockedDomainScope(parsed.Domains); err != nil {
			return err
		}
	case "blocked-ipv4":
		if len(parsed.Domains) != 0 {
			return fmt.Errorf("blocked-ipv4 source contains domain entries")
		}
		for _, prefix := range parsed.Prefixes {
			if !prefix.Addr().Is4() {
				return fmt.Errorf("blocked-ipv4 source contains IPv6 prefix %q", prefix)
			}
		}
	case "blocked-ipv6":
		if len(parsed.Domains) != 0 {
			return fmt.Errorf("blocked-ipv6 source contains domain entries")
		}
		for _, prefix := range parsed.Prefixes {
			if !prefix.Addr().Is6() {
				return fmt.Errorf("blocked-ipv6 source contains IPv4 prefix %q", prefix)
			}
		}
	case "force-vpn", "force-direct", "blocked":
		// These categories intentionally support domain and IP/CIDR entries.
	default:
		return fmt.Errorf("unsupported source category %q", category)
	}
	return nil
}


// IngestWithFallback updates the last-known-good state or reuses it when the
// source is configured with on_error: keep_previous.
func IngestWithFallback(ctx context.Context, root string, source config.Source, settings config.SourceSettings) (IngestResult, error) {
	if !source.Enabled {
		return IngestResult{}, fmt.Errorf("source %q is disabled", source.ID)
	}
	result, err := IngestSource(ctx, root, source, settings)
	if err == nil {
		if err := SaveSourceState(root, source.ID, source.Category, source.Format, result.Snapshot, result.Parsed); err != nil {
			return IngestResult{Snapshot: result.Snapshot}, fmt.Errorf("save last-known-good state: %w", err)
		}
		return result, nil
	}
	if source.OnError != "keep_previous" {
		return IngestResult{}, err
	}
	previous, stateErr := LoadSourceState(root, source.ID)
	if stateErr != nil {
		return IngestResult{}, fmt.Errorf("source %q failed (%v) and no usable previous state exists: %w", source.ID, err, stateErr)
	}
	if err := validateCachedSignedSourceIntegrity(root, source, previous); err != nil {
		return IngestResult{}, fmt.Errorf("source %q failed and cached state integrity does not match its signed envelope: %w", source.ID, err)
	}
	if err := validateCachedSourceFreshness(source, previous, time.Now().UTC()); err != nil {
		return IngestResult{}, fmt.Errorf("source %q failed and cached state is not fresh enough for fallback: %w", source.ID, err)
	}
	if previous.Category != source.Category || previous.Format != source.Format {
		return IngestResult{}, fmt.Errorf("source %q failed and previous state category/format no longer matches configuration", source.ID)
	}
	return IngestResult{
		Parsed: previous.Parsed, Stats: previous.Parsed.Stats, Verification: previous.Verification,
		UsedPrevious: true, LastError: err.Error(),
	}, nil
}


// validateBlockedDomainScope prevents external blocked-domain feeds from
// introducing single-label or Public Suffix List boundary rules. Such entries
// can match a much broader namespace than an ordinary registrable domain.
func validateBlockedDomainScope(domains []string) error {
	var singleLabel, publicSuffixes []string
	for _, domain := range domains {
		if !strings.Contains(domain, ".") {
			singleLabel = append(singleLabel, domain)
			continue
		}
		if suffix, _ := publicsuffix.PublicSuffix(domain); domain == suffix {
			publicSuffixes = append(publicSuffixes, domain)
		}
	}
	if len(singleLabel) == 0 && len(publicSuffixes) == 0 {
		return nil
	}
	return fmt.Errorf("blocked-domains source contains unsafe broad rules: %d single-label and %d public-suffix entries (examples: %s)",
		len(singleLabel), len(publicSuffixes), strings.Join(firstDomainExamples(singleLabel, publicSuffixes, 5), ", "))
}

func firstDomainExamples(singleLabel, publicSuffixes []string, limit int) []string {
	out := make([]string, 0, limit)
	for _, values := range [][]string{publicSuffixes, singleLabel} {
		for _, value := range values {
			if len(out) == limit {
				return out
			}
			out = append(out, value)
		}
	}
	return out
}


// validateCachedSourceFreshness prevents keep_previous from silently extending
// the trust window of a signed feed beyond the max_age accepted at ingestion.
// The freshness limit applies to the publisher's signed BuiltAt timestamp,
// not the local download or verification timestamp.
func validateCachedSourceFreshness(source config.Source, state SourceState, now time.Time) error {
	if source.Signature == nil {
		return nil
	}
	if state.Verification == nil {
		return fmt.Errorf("signed source has no cached verification metadata")
	}
	maxAge, err := time.ParseDuration(source.Signature.MaxAge)
	if err != nil || maxAge <= 0 || maxAge > 30*24*time.Hour {
		return fmt.Errorf("invalid signature max_age")
	}
	if now.IsZero() {
		return fmt.Errorf("fallback verification clock is required")
	}
	age := now.UTC().Sub(state.Verification.BuiltAt)
	if age < -5*time.Minute {
		return fmt.Errorf("cached signed source timestamp is too far in the future")
	}
	if age > maxAge {
		return fmt.Errorf("cached signed source is stale: age %s exceeds max_age %s", age.Round(time.Second), maxAge)
	}
	return nil
}
