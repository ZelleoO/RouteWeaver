package sources

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/config"
)

type IngestResult struct {
	Snapshot SavedSnapshot
	Parsed   ParsedList
	Stats    ParseStats
}

// IngestSource fetches an enabled source, saves its raw response, then parses it.
// Raw data is retained even when parsing fails, for diagnostics and audit.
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
	snapshot, err := SaveSnapshot(root, source.ID, fetched)
	if err != nil {
		return IngestResult{}, fmt.Errorf("save raw source snapshot: %w", err)
	}

	var parsed ParsedList
	switch source.Format {
	case "domain-list":
		parsed, err = ParseDomainList(bytes.NewReader(fetched.Body))
	case "ip-list":
		parsed, err = ParseIPList(bytes.NewReader(fetched.Body))
	case "mixed-list":
		parsed, err = ParseMixedList(bytes.NewReader(fetched.Body))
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
	return IngestResult{Snapshot: snapshot, Parsed: parsed, Stats: parsed.Stats}, nil
}

func validateParsedCategory(category string, parsed ParsedList) error {
	switch category {
	case "blocked-domains":
		if len(parsed.Prefixes) != 0 {
			return fmt.Errorf("blocked-domains source contains IP/CIDR entries")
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
