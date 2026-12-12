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
      commercial_use_allowed: true
      share_alike: false
      evidence:
        type: "explicit-data-license"
        url: "https://example.org/data-license"
        scope: "feed-data"
        reviewed_at: "2026-12-09"
      attribution_required: false
`

func TestDecodeSourceFile(t *testing.T) {
	got, err := DecodeSourceFile(strings.NewReader(validSources))
	if err != nil { t.Fatal(err) }
	if len(got.Sources) != 1 || got.Sources[0].ID != "feed-one" { t.Fatalf("unexpected source data: %+v", got.Sources) }
	license := got.Sources[0].License
	if license.CommercialUseAllowed == nil || !*license.CommercialUseAllowed || license.ShareAlike == nil || *license.ShareAlike {
		t.Fatalf("source license reuse terms were not decoded: %+v", license)
	}
}

func TestDecodeSourceFileRejectsEnabledUnlicensedSource(t *testing.T) {
	input := strings.Replace(validSources, "enabled: false", "enabled: true", 1)
	input = strings.Replace(input, "redistribution_allowed: true", "redistribution_allowed: false", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil { t.Fatal("expected redistribution validation error") }
}

func TestDecodeSourceFileAcceptsLocalUseOnlySource(t *testing.T) {
	input := strings.Replace(validSources, "redistribution_allowed: true", "redistribution_allowed: false", 1)
	input = strings.Replace(input, "      attribution_required: false", `      local_use_allowed: true
      local_use_evidence:
        type: "explicit-data-license"
        url: "https://example.org/local-use-terms"
        scope: "feed-data-local-use"
        reviewed_at: "2026-12-11"
      attribution_required: false`, 1)
	registry, err := DecodeSourceFile(strings.NewReader(strings.Replace(input, "enabled: false", "enabled: true", 1)))
	if err != nil { t.Fatalf("valid local-only feed rejected: %v", err) }
	if !registry.Sources[0].License.LocalUseAllowed || registry.Sources[0].License.RedistributionAllowed {
		t.Fatalf("local-only permissions decoded incorrectly: %+v", registry.Sources[0].License)
	}
	if err := registry.ValidateForPublication(); err == nil {
		t.Fatal("local-only source must not pass public publication validation")
	}
}

func TestDecodeSourceFileRejectsLocalOnlySourceWithoutEvidence(t *testing.T) {
	input := strings.Replace(validSources, "enabled: false", "enabled: true", 1)
	input = strings.Replace(input, "redistribution_allowed: true", "redistribution_allowed: false", 1)
	input = strings.Replace(input, "      evidence:\n        type: \"explicit-data-license\"\n        url: \"https://example.org/data-license\"\n        scope: \"feed-data\"\n        reviewed_at: \"2026-12-09\"\n", "", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("local-only source without explicit local-use permission/evidence must be rejected")
	}
}

func TestValidateForPublicationAcceptsOnlyRedistributableFeeds(t *testing.T) {
	registry, err := DecodeSourceFile(strings.NewReader(strings.Replace(validSources, "enabled: false", "enabled: true", 1)))
	if err != nil { t.Fatal(err) }
	if err := registry.ValidateForPublication(); err != nil {
		t.Fatalf("explicitly redistributable source should pass publication validation: %v", err)
	}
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


func TestDecodeSourceFileRejectsRedistributionWithoutFeedEvidence(t *testing.T) {
	input := strings.Replace(validSources, `      evidence:
        type: "explicit-data-license"
        url: "https://example.org/data-license"
        scope: "feed-data"
        reviewed_at: "2026-12-09"
`, "", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("expected redistribution evidence requirement")
	}
}

func TestDecodeSourceFileRejectsRepositoryCodeOnlyEvidence(t *testing.T) {
	input := strings.Replace(validSources, `scope: "feed-data"`, `scope: "repository-code"`, 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("repository code license must not authorize feed data redistribution")
	}
}

func TestDecodeSourceFileRejectsInvalidEvidenceType(t *testing.T) {
	input := strings.Replace(validSources, `type: "explicit-data-license"`, `type: "repository-license"`, 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("expected invalid evidence type rejection")
	}
}

func TestDecodeSourceFileRejectsInsecureEvidenceURL(t *testing.T) {
	input := strings.Replace(validSources, "https://example.org/data-license", "http://example.org/data-license", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("expected insecure evidence URL rejection")
	}
}

func TestDecodeSourceFileRejectsMissingEvidenceReviewDate(t *testing.T) {
	input := strings.Replace(validSources, `        reviewed_at: "2026-12-09"
`, "", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("expected evidence review date requirement")
	}
}

func TestDecodeSourceFileAcceptsWrittenPermissionEvidence(t *testing.T) {
	input := strings.Replace(validSources, `type: "explicit-data-license"`, `type: "written-permission"`, 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err != nil {
		t.Fatalf("expected written permission evidence to be accepted: %v", err)
	}
}

func TestDecodeSourceFileAcceptsEnabledSourceWithFeedEvidence(t *testing.T) {
	input := strings.Replace(validSources, "enabled: false", "enabled: true", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err != nil {
		t.Fatalf("enabled source with feed-specific evidence should be accepted: %v", err)
	}
}

func TestDecodeSourceFileRejectsHTTPExplicitDataLicenseURL(t *testing.T) {
	input := strings.Replace(validSources, "https://example.org/license", "http://example.org/license", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("explicit data license URL must use HTTPS")
	}
}

func TestDecodeSourceFileRejectsInvalidEvidenceReviewDate(t *testing.T) {
	input := strings.Replace(validSources, "2026-12-09", "09-12-2026", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("expected invalid evidence review date rejection")
	}
}

func TestDecodeSourceFileAcceptsExplicitBoundedInvalidEntrySkip(t *testing.T) {
	input := strings.Replace(validSources, "on_error: \"keep_previous\"", "on_error: \"keep_previous\"\n    invalid_entries: \"skip\"\n    max_invalid_entries: 2500\n    max_invalid_percent: 0.2", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err != nil {
		t.Fatalf("expected bounded skip policy to validate: %v", err)
	}
}

func TestDecodeSourceFileRejectsSkipWithoutBothLimits(t *testing.T) {
	input := strings.Replace(validSources, "on_error: \"keep_previous\"", "on_error: \"keep_previous\"\n    invalid_entries: \"skip\"\n    max_invalid_entries: 2500", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("skip policy must require both absolute and percentage limits")
	}
}

func TestDecodeSourceFileRejectsSkipForNonDomainFormat(t *testing.T) {
	input := strings.Replace(validSources, "format: \"domain-list\"", "format: \"ip-list\"", 1)
	input = strings.Replace(input, "on_error: \"keep_previous\"", "on_error: \"keep_previous\"\n    invalid_entries: \"skip\"\n    max_invalid_entries: 10\n    max_invalid_percent: 0.1", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("skip policy must be limited to domain-list sources")
	}
}

func TestDecodeSourceFileRejectsInvalidEntrySkipAboveOnePercent(t *testing.T) {
	input := strings.Replace(validSources, "on_error: \"keep_previous\"", "on_error: \"keep_previous\"\n    invalid_entries: \"skip\"\n    max_invalid_entries: 10\n    max_invalid_percent: 1.01", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("skip policy must not allow an invalid-entry rate above one percent")
	}
}


func TestDecodeSourceFileRequiresExplicitCommercialAndShareAlikeTerms(t *testing.T) {
	input := strings.Replace(validSources, "      commercial_use_allowed: true\n", "", 1)
	input = strings.Replace(input, "enabled: false", "enabled: true", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("enabled source must declare commercial-use permission")
	}

	input = strings.Replace(validSources, "      share_alike: false\n", "", 1)
	input = strings.Replace(input, "enabled: false", "enabled: true", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("enabled source must declare share-alike status")
	}
}

func TestDecodeSourceFileRejectsNonCommercialEnabledSource(t *testing.T) {
	input := strings.Replace(validSources, "enabled: false", "enabled: true", 1)
	input = strings.Replace(input, "commercial_use_allowed: true", "commercial_use_allowed: false", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("v1 public source must allow commercial reuse")
	}
}

func TestDecodeSourceFileRejectsShareAlikeEnabledSource(t *testing.T) {
	input := strings.Replace(validSources, "enabled: false", "enabled: true", 1)
	input = strings.Replace(input, "share_alike: false", "share_alike: true", 1)
	if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
		t.Fatal("v1 public source must not impose share-alike obligations")
	}
}


func TestDecodeSourceFileAcceptsPinnedEd25519SignaturePolicy(t *testing.T) {
	input := strings.Replace(validSources,
		"    category: \"blocked-domains\"",
		"    category: \"blocked-domains\"\n    signature:\n      type: \"ed25519-snyfer-exact-list\"\n      public_key: \"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\"\n      max_age: \"48h\"\n      rollback_protection: true", 1)
	got, err := DecodeSourceFile(strings.NewReader(input))
	if err != nil { t.Fatal(err) }
	if got.Sources[0].Signature == nil || !got.Sources[0].Signature.RollbackProtection {
		t.Fatalf("signature policy was not decoded: %+v", got.Sources[0].Signature)
	}
}

func TestDecodeSourceFileRejectsUnsafeSignaturePolicy(t *testing.T) {
	base := strings.Replace(validSources,
		"    category: \"blocked-domains\"",
		"    category: \"blocked-domains\"\n    signature:\n      type: \"ed25519-snyfer-exact-list\"\n      public_key: \"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\"\n      max_age: \"48h\"\n      rollback_protection: true", 1)
	tests := []struct{name, old, replacement string}{
		{"unknown algorithm", "ed25519-snyfer-exact-list", "ed25519-unknown"},
		{"invalid key", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "not-a-key"},
		{"unbounded max age", "48h", "999h"},
		{"rollback disabled", "rollback_protection: true", "rollback_protection: false"},
		{"wrong format", "format: \"domain-list\"", "format: \"ip-list\""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := strings.Replace(base, test.old, test.replacement, 1)
			if _, err := DecodeSourceFile(strings.NewReader(input)); err == nil {
				t.Fatal("unsafe signature policy was accepted")
			}
		})
	}
}
