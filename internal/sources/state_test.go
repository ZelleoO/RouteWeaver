package sources

import (
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/config"
)

func testSourceState(t *testing.T, root string) ParsedList {
	t.Helper()
	parsed := ParsedList{
		Domains: []string{"example.org"},
		Stats: ParseStats{InputEntries: 1, UniqueEntries: 1},
	}
	snapshot := SavedSnapshot{Metadata: SnapshotMetadata{
		Downloaded: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
		SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}}
	if err := SaveSourceState(root, "feed-one", "blocked-domains", "domain-list", snapshot, parsed); err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestSaveAndLoadSourceState(t *testing.T) {
	root := t.TempDir()
	want := testSourceState(t, root)
	got, err := LoadSourceState(root, "feed-one")
	if err != nil { t.Fatal(err) }
	if got.SourceID != "feed-one" || got.Category != "blocked-domains" || got.Parsed.Domains[0] != want.Domains[0] {
		t.Fatalf("unexpected restored source state: %+v", got)
	}
}

func TestIngestWithFallbackUsesPreviousState(t *testing.T) {
	root := t.TempDir()
	want := testSourceState(t, root)
	source := config.Source{
		ID: "feed-one", Name: "Feed", Enabled: true,
		URL: "https://127.0.0.1/list.txt", Format: "domain-list",
		Category: "blocked-domains", OnError: "keep_previous",
	}
	settings := config.SourceSettings{FetchTimeout: "1s", MaxDownloadSizeMB: 1}
	got, err := IngestWithFallback(context.Background(), root, source, settings)
	if err != nil { t.Fatal(err) }
	if !got.UsedPrevious || got.LastError == "" {
		t.Fatalf("expected previous state fallback, got %+v", got)
	}
	if len(got.Parsed.Domains) != 1 || got.Parsed.Domains[0] != want.Domains[0] {
		t.Fatalf("unexpected fallback data: %+v", got.Parsed)
	}
}

func TestIngestWithFallbackFailsWhenConfigured(t *testing.T) {
	root := t.TempDir()
	source := config.Source{
		ID: "feed-one", Name: "Feed", Enabled: true,
		URL: "https://127.0.0.1/list.txt", Format: "domain-list",
		Category: "blocked-domains", OnError: "fail",
	}
	settings := config.SourceSettings{FetchTimeout: "1s", MaxDownloadSizeMB: 1}
	if _, err := IngestWithFallback(context.Background(), root, source, settings); err == nil {
		t.Fatal("expected source failure to be propagated")
	}
}

func TestSaveSourceStateRejectsEmptyData(t *testing.T) {
	err := SaveSourceState(t.TempDir(), "feed-one", "blocked-ipv4", "ip-list",
		SavedSnapshot{Metadata: SnapshotMetadata{Downloaded: time.Now()}},
		ParsedList{Prefixes: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}})
	if err == nil { t.Fatal("expected empty parsed state rejection") }
}

func TestIngestWithFallbackDoesNotUseDisabledSource(t *testing.T) {
	root := t.TempDir()
	testSourceState(t, root)
	source := config.Source{ID: "feed-one", Enabled: false, OnError: "keep_previous"}
	_, err := IngestWithFallback(context.Background(), root, source, config.SourceSettings{})
	if err == nil { t.Fatal("disabled source must not reuse cached state") }
}

func TestIngestWithFallbackRejectsChangedCategory(t *testing.T) {
	root := t.TempDir()
	testSourceState(t, root)
	source := config.Source{
		ID: "feed-one", Enabled: true, OnError: "keep_previous",
		URL: "https://127.0.0.1/list.txt", Format: "domain-list",
		Category: "force-vpn",
	}
	_, err := IngestWithFallback(context.Background(), root, source, config.SourceSettings{FetchTimeout: "1s", MaxDownloadSizeMB: 1})
	if err == nil { t.Fatal("expected category mismatch to reject cached state") }
}

func TestSaveSourceStateReplacesPreviousState(t *testing.T) {
	root := t.TempDir()
	testSourceState(t, root)
	parsed := ParsedList{
		Domains: []string{"new.example"},
		Stats: ParseStats{InputEntries: 1, UniqueEntries: 1},
	}
	snapshot := SavedSnapshot{Metadata: SnapshotMetadata{
		Downloaded: time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC),
		SHA256: "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
	}}
	if err := SaveSourceState(root, "feed-one", "blocked-domains", "domain-list", snapshot, parsed); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSourceState(root, "feed-one")
	if err != nil { t.Fatal(err) }
	if got.Parsed.Domains[0] != "new.example" { t.Fatalf("state was not updated: %+v", got.Parsed) }
}

func TestSourceStatePersistsRejectedEntryStats(t *testing.T) {
	root := t.TempDir()
	parsed := ParsedList{
		Domains: []string{"example.org"},
		Stats: ParseStats{InputEntries: 3, UniqueEntries: 1, Duplicates: 1, RejectedEntries: 1},
	}
	snapshot := SavedSnapshot{Metadata: SnapshotMetadata{
		Downloaded: time.Now(),
		SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}}
	if err := SaveSourceState(root, "feed-one", "blocked-domains", "domain-list", snapshot, parsed); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSourceState(root, "feed-one")
	if err != nil {
		t.Fatal(err)
	}
	if got.Parsed.Stats != parsed.Stats {
		t.Fatalf("rejected-entry stats were not persisted: got %+v want %+v", got.Parsed.Stats, parsed.Stats)
	}
}

func TestLoadSourceStateRejectsMissingOrFutureTimestamp(t *testing.T) {
	root := t.TempDir()
	testSourceState(t, root)
	path := filepath.Join(root, "state", "sources", "feed-one.json")

	for _, timestamp := range []string{"0001-01-01T00:00:00Z", time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339Nano)} {
		t.Run(timestamp, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var state SourceState
			if err := json.Unmarshal(data, &state); err != nil {
				t.Fatal(err)
			}
			state.UpdatedAt, err = time.Parse(time.RFC3339Nano, timestamp)
			if err != nil {
				t.Fatal(err)
			}
			data, err = json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadSourceState(root, "feed-one"); err == nil {
				t.Fatal("invalid source-state timestamp was accepted")
			}
		})
	}
}

func TestSaveSourceStateRejectsFutureTimestamp(t *testing.T) {
	snapshot := SavedSnapshot{Metadata: SnapshotMetadata{
		Downloaded: time.Now().Add(24 * time.Hour),
		SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}}
	parsed := ParsedList{
		Domains: []string{"example.org"},
		Stats: ParseStats{InputEntries: 1, UniqueEntries: 1},
	}
	if err := SaveSourceState(t.TempDir(), "feed-one", "blocked-domains", "domain-list", snapshot, parsed); err == nil {
		t.Fatal("future source-state timestamp was accepted")
	}
}


func TestValidateSourceTrustTransition(t *testing.T) {
	base := &SignatureMetadata{
		Type: "ed25519-snyfer-exact-list", Version: 100,
		KeySHA256: strings.Repeat("a", 64),
		EnvelopeSHA256: strings.Repeat("b", 64),
	}
	tests := []struct {
		name string
		previous *SignatureMetadata
		next *SignatureMetadata
		wantErr bool
	}{
		{"unsigned to unsigned", nil, nil, false},
		{"signed to unsigned", base, nil, true},
		{"unsigned to signed", nil, base, true},
		{"same signed version and envelope", base, base, false},
		{"higher signed version", base, &SignatureMetadata{Type: base.Type, Version: 101, KeySHA256: base.KeySHA256, EnvelopeSHA256: strings.Repeat("c", 64)}, false},
		{"lower signed version", base, &SignatureMetadata{Type: base.Type, Version: 99, KeySHA256: base.KeySHA256, EnvelopeSHA256: strings.Repeat("c", 64)}, true},
		{"same version changed envelope", base, &SignatureMetadata{Type: base.Type, Version: 100, KeySHA256: base.KeySHA256, EnvelopeSHA256: strings.Repeat("c", 64)}, true},
		{"changed key", base, &SignatureMetadata{Type: base.Type, Version: 101, KeySHA256: strings.Repeat("d", 64), EnvelopeSHA256: strings.Repeat("c", 64)}, true},
		{"changed signature type", base, &SignatureMetadata{Type: "other", Version: 101, KeySHA256: base.KeySHA256, EnvelopeSHA256: strings.Repeat("c", 64)}, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateSourceTrustTransition(test.previous, test.next)
			if (err != nil) != test.wantErr {
				t.Fatalf("validateSourceTrustTransition() error = %v, wantErr %t", err, test.wantErr)
			}
		})
	}
}


func TestValidateSourceStateTrustMatchesBuildConfiguration(t *testing.T) {
	_, _, publicKey := newSnyferTestKeys(t)
	fingerprint, err := SignatureKeyFingerprint(publicKey)
	if err != nil { t.Fatal(err) }
	_, _, otherPublicKey := newSnyferTestKeys(t)

	unsignedSource := config.Source{ID: "feed-trust"}
	unsignedState := SourceState{SourceID: "feed-trust"}
	if err := ValidateSourceStateTrust(unsignedSource, unsignedState); err != nil {
		t.Fatalf("unsigned source/state should match: %v", err)
	}

	signedSource := config.Source{
		ID: "feed-trust",
		Signature: &config.SourceSignature{
			Type: "ed25519-snyfer-exact-list", PublicKey: publicKey,
			MaxAge: "48h", RollbackProtection: true,
		},
	}
	signedState := SourceState{
		SourceID: "feed-trust",
		Verification: &SignatureMetadata{
			Type: "ed25519-snyfer-exact-list", KeySHA256: fingerprint,
		},
	}
	if err := ValidateSourceStateTrust(signedSource, signedState); err != nil {
		t.Fatalf("matching signed source/state should pass: %v", err)
	}

	tests := []struct {
		name string
		source config.Source
		state SourceState
	}{
		{"unsigned config with signed state", unsignedSource, signedState},
		{"signed config with unsigned state", signedSource, unsignedState},
		{"signed config with different key", func() config.Source {
			s := signedSource
			s.Signature = &config.SourceSignature{
				Type: "ed25519-snyfer-exact-list", PublicKey: otherPublicKey,
				MaxAge: "48h", RollbackProtection: true,
			}
			return s
		}(), signedState},
		{"signed config without rollback protection", func() config.Source {
			s := signedSource
			s.Signature = &config.SourceSignature{
				Type: "ed25519-snyfer-exact-list", PublicKey: publicKey,
				MaxAge: "48h", RollbackProtection: false,
			}
			return s
		}(), signedState},
		{"different signature type", func() config.Source {
			s := signedSource
			s.Signature = &config.SourceSignature{
				Type: "ed25519-other", PublicKey: publicKey,
				MaxAge: "48h", RollbackProtection: true,
			}
			return s
		}(), signedState},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidateSourceStateTrust(test.source, test.state); err == nil {
				t.Fatal("mismatched source/state trust configuration was accepted")
			}
		})
	}
}
