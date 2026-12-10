package config

import (
	"strings"
	"testing"
)

const validSources = `schema_version: "1.0"
settings:
  fetch_timeout: "30s"
  max_download_size_mb: 25
  verify_tls: true
  retain_raw_snapshots: true
sources:
  - id: "feed-one"
    name: "Example feed"
    enabled: false
    url: "https://example.org/list.txt"
    format: "domain-list"
    category: "blocked-domains"
    update_interval: "24h"
    on_error: "keep_previous"
    license:
      name: "CC0-1.0"
      url: "https://example.org/license"
      redistribution_allowed: true
      attribution_required: false
`

func TestDecodeSourceFile(t *testing.T) {
	got, err := DecodeSourceFile(strings.NewReader(validSources))
	if err != nil { t.Fatal(err) }
	if len(got.Sources) != 1 || got.Sources[0].ID != "feed-one" { t.Fatalf("unexpected source data: %+v", got.Sources) }
}

func TestDecodeSourceFileRejectsEnabledUnlicensedSource(t *testing.T) {
	input := strings.Replace(validSources, "enabled: false", "enabled: true", 1)
	input = strings.Replace(input, "redistribution_allowed: true", "redistribution_allowed: false", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil { t.Fatal("expected redistribution validation error") }
}

func TestDecodeSourceFileRejectsDuplicateIDs(t *testing.T) {
	input := strings.Replace(validSources, "sources:\n  - id:", "sources:\n  - id:", 1)
	input += strings.Replace(validSources[strings.Index(validSources, "  - id:"):], "feed-one", "feed-one", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil { t.Fatal("expected duplicate ID error") }
}

func TestDecodeSourceFileRejectsHTTPSource(t *testing.T) {
	input := strings.Replace(validSources, "https://example.org/list.txt", "http://example.org/list.txt", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil { t.Fatal("expected HTTPS requirement error") }
}

func TestDecodeSourceFileRejectsUnsafeSourceID(t *testing.T) {
	input := strings.Replace(validSources, "feed-one", "../outside", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil { t.Fatal("expected unsafe source ID error") }
}

func TestDecodeSourceFileRejectsPrivateLiteralURL(t *testing.T) {
	input := strings.Replace(validSources, "https://example.org/list.txt", "https://127.0.0.1/list.txt", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil { t.Fatal("expected private URL error") }
}

func TestDecodeSourceFileRejectsURLUserInfo(t *testing.T) {
	input := strings.Replace(validSources, "https://example.org/list.txt", "https://user:pass@example.org/list.txt", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil { t.Fatal("expected URL user info error") }
}

func TestDecodeSourceFileRequiresAttributionWhenLicenseDemandsIt(t *testing.T) {
	input := strings.Replace(validSources, "enabled: false", "enabled: true", 1)
	input = strings.Replace(input, "attribution_required: false", "attribution_required: true", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("expected missing attribution statement error")
	}
	input = strings.Replace(input, "attribution_required: true", "attribution_required: true\n      attribution: \"Example feed authors\"", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err != nil {
		t.Fatalf("expected valid attribution statement, got %v", err)
	}
}

func TestDecodeSourceFileRejectsCredentialBearingURL(t *testing.T) {
	input := strings.Replace(validSources, "https://example.org/list.txt", "https://example.org/list.txt?access_token=secret", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("expected credential-bearing source URL rejection")
	}
}

func TestDecodeSourceFileRejectsInvalidQualityThresholds(t *testing.T) {
	input := strings.Replace(validSources, "on_error: \"keep_previous\"", "on_error: \"keep_previous\"\n    min_entries: -1", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("expected negative min_entries to be rejected")
	}
	input = strings.Replace(validSources, "on_error: \"keep_previous\"", "on_error: \"keep_previous\"\n    max_change_percent: 1001", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("expected excessive max_change_percent to be rejected")
	}
}
