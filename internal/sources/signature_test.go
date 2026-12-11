package sources

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/config"
)

type testSnyferEnvelope struct {
	Version int64 `json:"version"`
	BuiltAt string `json:"builtAt"`
	Domains []string `json:"domains"`
	Signature string `json:"sig"`
}

func signedSnyferFixture(t *testing.T, privateKey ed25519.PrivateKey, builtAt time.Time, domains []string) []byte {
	t.Helper()
	domainsJSON, err := json.Marshal(domains)
	if err != nil { t.Fatal(err) }
	digest := sha256.Sum256(domainsJSON)
	message := "snyfer-exact-list|v=" + itoa64(builtAt.Unix()) +
		"|builtAt=" + builtAt.UTC().Format(time.RFC3339Nano) +
		"|count=" + itoa64(int64(len(domains))) +
		"|sha256=" + hex.EncodeToString(digest[:])
	signature := ed25519.Sign(privateKey, []byte(message))
	envelope := testSnyferEnvelope{
		Version: builtAt.Unix(), BuiltAt: builtAt.UTC().Format(time.RFC3339Nano),
		Domains: domains, Signature: base64.RawURLEncoding.EncodeToString(signature),
	}
	encoded, err := json.Marshal(envelope)
	if err != nil { t.Fatal(err) }
	return encoded
}

func itoa64(value int64) string {
	return fmt.Sprintf("%d", value)
}

func newSnyferTestKeys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, string) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil { t.Fatal(err) }
	return publicKey, privateKey, base64.StdEncoding.EncodeToString(publicKey)
}

func TestVerifySnyferSignedFeedAcceptsValidEnvelope(t *testing.T) {
	publicKey, privateKey, encodedKey := newSnyferTestKeys(t)
	_ = publicKey
	now := time.Now().UTC().Truncate(time.Second)
	data := signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example", "b.example"})
	got, metadata, err := VerifySnyferSignedFeed(data, encodedKey, 48*time.Hour, now)
	if err != nil { t.Fatal(err) }
	if string(got) != "a.example\nb.example\n" {
		t.Fatalf("unexpected normalized payload: %q", got)
	}
	if metadata.Version != now.Add(-time.Minute).Unix() || metadata.Type != "ed25519-snyfer-exact-list" {
		t.Fatalf("unexpected signature metadata: %+v", metadata)
	}
	for name, value := range map[string]string{
		"key": metadata.KeySHA256, "envelope": metadata.EnvelopeSHA256, "domains": metadata.DomainsSHA256,
	} {
		if !validSHA256(value) { t.Fatalf("%s digest is invalid: %q", name, value) }
	}
}

func TestVerifySnyferSignedFeedRejectsTamperingAndMalformedInput(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	valid := signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example", "b.example"})
	var envelope map[string]any
	if err := json.Unmarshal(valid, &envelope); err != nil { t.Fatal(err) }
	envelope["domains"] = []any{"a.example", "evil.example"}
	tampered, err := json.Marshal(envelope)
	if err != nil { t.Fatal(err) }

	tests := []struct{name string; data []byte}{
		{"tampered domains", tampered},
		{"trailing JSON", append(append([]byte{}, valid...), []byte("{}")...)},
		{"trailing garbage", append(append([]byte{}, valid...), []byte("oops")...)},
		{"unknown field", append(append([]byte{}, valid[:len(valid)-1]...), []byte(`, "extra": true}`)...)} ,
		{"truncated JSON", valid[:len(valid)/2]},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, _, err := VerifySnyferSignedFeed(test.data, encodedKey, 48*time.Hour, now); err == nil {
				t.Fatal("invalid signed envelope was accepted")
			}
		})
	}
}

func TestVerifySnyferSignedFeedRejectsWrongKeyStaleFutureAndNonCanonicalDomains(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	_, _, wrongKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	tests := []struct{name string; data []byte; key string; maxAge time.Duration}{
		{"wrong key", signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example"}), wrongKey, 48*time.Hour},
		{"stale", signedSnyferFixture(t, privateKey, now.Add(-72*time.Hour), []string{"a.example"}), encodedKey, 48*time.Hour},
		{"future", signedSnyferFixture(t, privateKey, now.Add(10*time.Minute), []string{"a.example"}), encodedKey, 48*time.Hour},
		{"unsorted", signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"b.example", "a.example"}), encodedKey, 48*time.Hour},
		{"duplicate", signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example", "a.example"}), encodedKey, 48*time.Hour},
		{"noncanonical", signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"A.example"}), encodedKey, 48*time.Hour},
		{"invalid max age", signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example"}), encodedKey, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, _, err := VerifySnyferSignedFeed(test.data, test.key, test.maxAge, now); err == nil {
				t.Fatal("invalid signature/source metadata was accepted")
			}
		})
	}
}

func signedTestSource(key string) config.Source {
	return config.Source{
		ID: "snyfer-risk-domains", Name: "Snyfer signed test", Enabled: true,
		URL: "https://example.org/signed.json", Format: "domain-list", Category: "blocked-domains",
		MinEntries: 1, OnError: "keep_previous",
		Signature: &config.SourceSignature{
			Type: "ed25519-snyfer-exact-list", PublicKey: key,
			MaxAge: "48h", RollbackProtection: true,
		},
	}
}

func seedSignedSourceState(t *testing.T, root string, source config.Source, body []byte, downloaded time.Time) SignatureMetadata {
	t.Helper()
	parsedBody, metadata, err := VerifySnyferSignedFeed(body, source.Signature.PublicKey, 48*time.Hour, downloaded)
	if err != nil { t.Fatal(err) }
	parsed, err := ParseDomainList(strings.NewReader(string(parsedBody)))
	if err != nil { t.Fatal(err) }
	snapshot, err := SaveSnapshot(root, source.ID, FetchResult{
		URL: source.URL, StatusCode: 200, Body: body, DownloadedAt: downloaded,
		Verification: &metadata,
	})
	if err != nil { t.Fatal(err) }
	if err := SaveSourceState(root, source.ID, source.Category, source.Format, snapshot, parsed); err != nil {
		t.Fatal(err)
	}
	return metadata
}

func TestIngestRejectsBadSignatureBeforeSavingOrParsing(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	body := signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example"})
	body = []byte(strings.Replace(string(body), "a.example", "evil.example", 1))
	root := t.TempDir()
	_, err := ingestFetchedSource(root, signedTestSource(encodedKey), FetchResult{
		URL: "https://example.org/signed.json", StatusCode: 200, Body: body, DownloadedAt: now,
	})
	if err == nil || !strings.Contains(err.Error(), "signature verification failed") {
		t.Fatalf("expected signature failure, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "snapshots", "raw")); !os.IsNotExist(statErr) {
		t.Fatalf("unverified source was saved before verification: %v", statErr)
	}
}

func TestIngestRejectsSignedVersionRollbackAndSameVersionMutation(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	source := signedTestSource(encodedKey)
	root := t.TempDir()
	previousTime := now.Add(-2 * time.Minute)
	previousBody := signedSnyferFixture(t, privateKey, previousTime, []string{"a.example"})
	previous := seedSignedSourceState(t, root, source, previousBody, now.Add(-time.Minute))
	before, err := LoadSourceState(root, source.ID)
	if err != nil { t.Fatal(err) }
	snapshotPattern := filepath.Join(root, "snapshots", "raw", source.ID, "*.txt")
	beforeSnapshots, err := filepath.Glob(snapshotPattern)
	if err != nil { t.Fatal(err) }

	rollbackBody := signedSnyferFixture(t, privateKey, previousTime.Add(-time.Second), []string{"a.example"})
	_, err = ingestFetchedSource(root, source, FetchResult{
		URL: source.URL, StatusCode: 200, Body: rollbackBody, DownloadedAt: now,
	})
	if err == nil || !strings.Contains(err.Error(), "version rollback") {
		t.Fatalf("expected version rollback rejection, got %v", err)
	}
	assertSignedLKGUnchanged(t, root, source.ID, before, beforeSnapshots)

	mutatedSameVersion := signedSnyferFixture(t, privateKey, previousTime, []string{"b.example"})
	_, err = ingestFetchedSource(root, source, FetchResult{
		URL: source.URL, StatusCode: 200, Body: mutatedSameVersion, DownloadedAt: now.Add(time.Second),
	})
	if err == nil || !strings.Contains(err.Error(), "reused signed version") {
		t.Fatalf("expected same-version content mutation rejection, got %v", err)
	}
	assertSignedLKGUnchanged(t, root, source.ID, before, beforeSnapshots)

	if previous.Version != previousTime.Unix() { t.Fatal("test fixture version mismatch") }
}

func assertSignedLKGUnchanged(t *testing.T, root, sourceID string, before SourceState, beforeSnapshots []string) {
	t.Helper()
	after, err := LoadSourceState(root, sourceID)
	if err != nil { t.Fatalf("last-known-good state was lost after rejected update: %v", err) }
	if after.RawSHA256 != before.RawSHA256 || !after.UpdatedAt.Equal(before.UpdatedAt) ||
		after.Verification == nil || before.Verification == nil ||
		after.Verification.Version != before.Verification.Version ||
		len(after.Parsed.Domains) != len(before.Parsed.Domains) || after.Parsed.Domains[0] != before.Parsed.Domains[0] {
		t.Fatalf("rejected update modified last-known-good state: before=%+v after=%+v", before, after)
	}
	afterSnapshots, err := filepath.Glob(filepath.Join(root, "snapshots", "raw", sourceID, "*.txt"))
	if err != nil { t.Fatal(err) }
	if len(afterSnapshots) != len(beforeSnapshots) {
		t.Fatalf("rejected version wrote a raw snapshot: before=%d after=%d", len(beforeSnapshots), len(afterSnapshots))
	}
}

func TestRejectedSignedQualityUpdatePreservesPreviousLKG(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	source := signedTestSource(encodedKey)
	source.MinEntries = 2
	root := t.TempDir()
	previousTime := now.Add(-2 * time.Minute)
	previousBody := signedSnyferFixture(t, privateKey, previousTime, []string{"a.example"})
	seedSignedSourceState(t, root, source, previousBody, now.Add(-time.Minute))
	before, err := LoadSourceState(root, source.ID)
	if err != nil { t.Fatal(err) }

	candidateTime := now.Add(-30 * time.Second)
	candidateBody := signedSnyferFixture(t, privateKey, candidateTime, []string{"b.example"})
	_, err = ingestFetchedSource(root, source, FetchResult{
		URL: source.URL, StatusCode: 200, Body: candidateBody, DownloadedAt: now,
	})
	if err == nil || !strings.Contains(err.Error(), "below min_entries") {
		t.Fatalf("expected quality rejection for candidate update, got %v", err)
	}
	after, err := LoadSourceState(root, source.ID)
	if err != nil { t.Fatalf("previous LKG was lost after quality rejection: %v", err) }
	if after.RawSHA256 != before.RawSHA256 || after.Verification.Version != before.Verification.Version ||
		after.Parsed.Domains[0] != before.Parsed.Domains[0] {
		t.Fatalf("quality-rejected update replaced LKG: before=%+v after=%+v", before, after)
	}
	snapshots, err := filepath.Glob(filepath.Join(root, "snapshots", "raw", source.ID, "*.txt"))
	if err != nil { t.Fatal(err) }
	if len(snapshots) != 2 {
		t.Fatalf("verified but quality-rejected candidate snapshot should be retained for review; got %d snapshots, want 2", len(snapshots))
	}
}

func TestIngestAcceptsIdenticalVersionAndPersistsVerificationMetadata(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	source := signedTestSource(encodedKey)
	root := t.TempDir()
	builtAt := now.Add(-time.Minute)
	body := signedSnyferFixture(t, privateKey, builtAt, []string{"a.example"})
	seedSignedSourceState(t, root, source, body, now.Add(-30*time.Second))

	result, err := ingestFetchedSource(root, source, FetchResult{
		URL: source.URL, StatusCode: 200, ContentType: "application/json",
		Body: body, DownloadedAt: now,
	})
	if err != nil { t.Fatal(err) }
	if result.Verification == nil || result.Verification.Version != builtAt.Unix() {
		t.Fatalf("verified metadata missing from ingest result: %+v", result)
	}
	if result.Snapshot.Metadata.Verification == nil ||
		result.Snapshot.Metadata.Verification.EnvelopeSHA256 != result.Verification.EnvelopeSHA256 {
		t.Fatal("snapshot metadata did not persist signature evidence")
	}
	if err := SaveSourceState(root, source.ID, source.Category, source.Format, result.Snapshot, result.Parsed); err != nil {
		t.Fatal(err)
	}
	state, err := LoadSourceState(root, source.ID)
	if err != nil { t.Fatal(err) }
	if state.Verification == nil || state.Verification.KeySHA256 != result.Verification.KeySHA256 {
		t.Fatalf("last-known-good state did not persist verification evidence: %+v", state.Verification)
	}
}

func TestIngestFallbackRejectsUnsignedPreviousStateForSignedSource(t *testing.T) {
	root := t.TempDir()
	parsed := ParsedList{Domains: []string{"a.example"}, Stats: ParseStats{InputEntries: 1, UniqueEntries: 1}}
	snapshot := SavedSnapshot{Metadata: SnapshotMetadata{
		Downloaded: time.Now().UTC(), SHA256: strings.Repeat("a", 64),
	}}
	if err := SaveSourceState(root, "snyfer-risk-domains", "blocked-domains", "domain-list", snapshot, parsed); err != nil {
		t.Fatal(err)
	}
	source := signedTestSource(base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize)))
	source.URL = "https://127.0.0.1/list.txt"
	_, err := IngestWithFallback(t.Context(), root, source, config.SourceSettings{
		FetchTimeout: "1s", MaxDownloadSizeMB: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "cached state is unsigned") {
		t.Fatalf("unsigned cached state bypassed signed-source requirement: %v", err)
	}
}


func TestIngestRejectsSigningKeyRotationWithoutReviewedBaseline(t *testing.T) {
	_, oldPrivate, oldPublicEncoded := newSnyferTestKeys(t)
	_, newPrivate, newPublicEncoded := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	oldBuiltAt := now.Add(-2 * time.Minute)
	oldBody := signedSnyferFixture(t, oldPrivate, oldBuiltAt, []string{"a.example"})
	root := t.TempDir()
	oldSource := signedTestSource(oldPublicEncoded)
	seedSignedSourceState(t, root, oldSource, oldBody, now.Add(-time.Minute))

	newBuiltAt := now.Add(-time.Minute)
	newBody := signedSnyferFixture(t, newPrivate, newBuiltAt, []string{"b.example"})
	newSource := signedTestSource(newPublicEncoded)
	_, err := ingestFetchedSource(root, newSource, FetchResult{
		URL: newSource.URL, StatusCode: 200, Body: newBody, DownloadedAt: now,
	})
	if err == nil || !strings.Contains(err.Error(), "different signing key") {
		t.Fatalf("unreviewed signing-key rotation was accepted: %v", err)
	}
}

func TestIngestFallbackRejectsStateVerifiedByDifferentKey(t *testing.T) {
	_, oldPrivate, oldPublicEncoded := newSnyferTestKeys(t)
	_, _, newPublicEncoded := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	oldSource := signedTestSource(oldPublicEncoded)
	oldBody := signedSnyferFixture(t, oldPrivate, now.Add(-time.Minute), []string{"a.example"})
	root := t.TempDir()
	seedSignedSourceState(t, root, oldSource, oldBody, now.Add(-30*time.Second))

	newSource := signedTestSource(newPublicEncoded)
	newSource.URL = "https://127.0.0.1/list.txt"
	_, err := IngestWithFallback(t.Context(), root, newSource, config.SourceSettings{
		FetchTimeout: "1s", MaxDownloadSizeMB: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "different signing key") {
		t.Fatalf("state from old signing key was used as fallback: %v", err)
	}
}


func TestIngestWithFallbackUsesOnlyMatchingVerifiedState(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	source := signedTestSource(encodedKey)
	source.URL = "https://127.0.0.1/list.txt"
	body := signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example"})
	root := t.TempDir()
	seedSignedSourceState(t, root, source, body, now.Add(-30*time.Second))

	got, err := IngestWithFallback(t.Context(), root, source, config.SourceSettings{
		FetchTimeout: "1s", MaxDownloadSizeMB: 1,
	})
	if err != nil { t.Fatal(err) }
	if !got.UsedPrevious || got.Verification == nil || got.Verification.KeySHA256 == "" || got.LastError == "" {
		t.Fatalf("expected matching verified last-known-good fallback: %+v", got)
	}
	if len(got.Parsed.Domains) != 1 || got.Parsed.Domains[0] != "a.example" {
		t.Fatalf("unexpected fallback data: %+v", got.Parsed)
	}
}


func TestSnapshotRejectsVerificationEvidenceForDifferentRawEnvelope(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	body := signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example"})
	_, metadata, err := VerifySnyferSignedFeed(body, encodedKey, 48*time.Hour, now)
	if err != nil { t.Fatal(err) }
	tampered := append(append([]byte{}, body...), []byte(" ")...)
	_, err = SaveSnapshot(t.TempDir(), "snyfer-risk-domains", FetchResult{
		URL: "https://example.org/signed.json", StatusCode: 200,
		Body: tampered, DownloadedAt: now, Verification: &metadata,
	})
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("snapshot accepted mismatched signature evidence: %v", err)
	}
}

func TestSourceStateRejectsParsedDataNotBoundToVerifiedEnvelope(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	source := signedTestSource(encodedKey)
	body := signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example"})
	_, metadata, err := VerifySnyferSignedFeed(body, encodedKey, 48*time.Hour, now)
	if err != nil { t.Fatal(err) }
	snapshot, err := SaveSnapshot(t.TempDir(), source.ID, FetchResult{
		URL: source.URL, StatusCode: 200, Body: body, DownloadedAt: now, Verification: &metadata,
	})
	if err != nil { t.Fatal(err) }
	altered := ParsedList{Domains: []string{"b.example"}, Stats: ParseStats{InputEntries: 1, UniqueEntries: 1}}
	if err := SaveSourceState(t.TempDir(), source.ID, source.Category, source.Format, snapshot, altered); err == nil {
		t.Fatal("source state accepted parsed data not bound to signed envelope")
	}
}


func TestIngestRejectsDowngradeFromSignedStateToUnsignedFeed(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	signedSource := signedTestSource(encodedKey)
	signedBody := signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example"})
	root := t.TempDir()
	seedSignedSourceState(t, root, signedSource, signedBody, now.Add(-30*time.Second))

	rawDir := filepath.Join(root, "snapshots", "raw")
	before, err := os.ReadDir(rawDir)
	if err != nil { t.Fatal(err) }

	unsignedSource := signedSource
	unsignedSource.Signature = nil
	_, err = ingestFetchedSource(root, unsignedSource, FetchResult{
		URL: unsignedSource.URL, StatusCode: 200, Body: []byte("evil.example\n"),
		DownloadedAt: now,
	})
	if err == nil || !strings.Contains(err.Error(), "trust downgrade rejected") {
		t.Fatalf("signed-to-unsigned ingestion downgrade was accepted: %v", err)
	}
	after, err := os.ReadDir(rawDir)
	if err != nil { t.Fatal(err) }
	if len(after) != len(before) {
		t.Fatalf("unsigned downgrade wrote a new snapshot: before=%d after=%d", len(before), len(after))
	}
	state, err := LoadSourceState(root, signedSource.ID)
	if err != nil { t.Fatal(err) }
	if state.Verification == nil || state.Verification.KeySHA256 == "" || state.Parsed.Domains[0] != "a.example" {
		t.Fatalf("verified last-known-good state was changed by unsigned downgrade: %+v", state)
	}
}

func TestIngestFallbackRejectsUnsignedConfigurationForSignedState(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	signedSource := signedTestSource(encodedKey)
	signedSource.URL = "https://127.0.0.1/list.txt"
	body := signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example"})
	root := t.TempDir()
	seedSignedSourceState(t, root, signedSource, body, now.Add(-30*time.Second))

	unsignedSource := signedSource
	unsignedSource.Signature = nil
	_, err := IngestWithFallback(t.Context(), root, unsignedSource, config.SourceSettings{
		FetchTimeout: "1s", MaxDownloadSizeMB: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "trust downgrade rejected") {
		t.Fatalf("unsigned configuration reused signed last-known-good state: %v", err)
	}
}


func TestIngestRejectsSignedSourceWithoutRuntimeRollbackProtection(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	source := signedTestSource(encodedKey)
	source.Signature.RollbackProtection = false
	body := signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example"})
	_, err := ingestFetchedSource(t.TempDir(), source, FetchResult{
		URL: source.URL, StatusCode: 200, Body: body, DownloadedAt: now,
	})
	if err == nil || !strings.Contains(err.Error(), "requires rollback_protection: true") {
		t.Fatalf("signed ingestion without rollback protection was accepted: %v", err)
	}
}


func TestVerifySourceSignatureDispatchesKnownVerifier(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	envelope := signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example"})
	body, metadata, err := verifySourceSignature("ed25519-snyfer-exact-list", envelope, encodedKey, 48*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "a.example\n" || metadata.Type != "ed25519-snyfer-exact-list" {
		t.Fatalf("unexpected verified payload: body=%q metadata=%+v", body, metadata)
	}
	parsed, err := ParseDomainList(strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	verifier := signatureVerifiers[metadata.Type]
	if !verifier.ValidateMetadata(metadata) || !verifier.ValidatePayload(metadata, metadata.EnvelopeSHA256, parsed) {
		t.Fatal("registered verifier rejected its own valid evidence")
	}
}

func TestVerifySourceSignatureRejectsUnknownVerifier(t *testing.T) {
	_, _, err := verifySourceSignature("unknown-provider-format", []byte("{}"), "", time.Hour, time.Now().UTC())
	if err == nil || !strings.Contains(err.Error(), "unsupported signature type") {
		t.Fatalf("unknown signature verifier did not fail closed: %v", err)
	}
}


func TestIngestFallbackRejectsExpiredSignedLastKnownGood(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	source := signedTestSource(encodedKey)
	source.URL = "https://127.0.0.1/list.txt"
	root := t.TempDir()

	// Seed a legitimately verified state while its envelope is still within
	// max_age. Later fallback must not treat the old verification as fresh.
	oldDownload := now.Add(-72 * time.Hour)
	oldBody := signedSnyferFixture(t, privateKey, oldDownload.Add(-time.Minute), []string{"a.example"})
	seedSignedSourceState(t, root, source, oldBody, oldDownload)

	_, err := IngestWithFallback(t.Context(), root, source, config.SourceSettings{
		FetchTimeout: "1s", MaxDownloadSizeMB: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "cached signed source is stale") {
		t.Fatalf("expired signed last-known-good state was reused: %v", err)
	}

	state, stateErr := LoadSourceState(root, source.ID)
	if stateErr != nil {
		t.Fatalf("stale last-known-good state should remain intact for operator review: %v", stateErr)
	}
	if state.Verification == nil || state.Parsed.Domains[0] != "a.example" {
		t.Fatalf("stale-state rejection modified the previous state: %+v", state)
	}
}


// A persisted hash and self-consistent JSON are not cryptographic proof. The
// fallback path must reopen the immutable envelope and verify Ed25519 again.
func TestIngestFallbackRejectsTamperedCachedSignedSnapshot(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	source := signedTestSource(encodedKey)
	source.URL = "https://127.0.0.1/list.txt"
	root := t.TempDir()
	body := signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example"})
	seedSignedSourceState(t, root, source, body, now.Add(-30*time.Second))

	state, err := LoadSourceState(root, source.ID)
	if err != nil { t.Fatal(err) }
	stamp := state.UpdatedAt.UTC().Format("20060102T150405.000000000Z")
	rawPath := filepath.Join(root, "snapshots", "raw", source.ID, stamp+"-"+state.RawSHA256[:12]+".txt")
	if err := os.WriteFile(rawPath, []byte("evil.example\n"), 0o640); err != nil { t.Fatal(err) }

	_, err = IngestWithFallback(t.Context(), root, source, config.SourceSettings{
		FetchTimeout: "1s", MaxDownloadSizeMB: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "snapshot hash mismatch") {
		t.Fatalf("tampered cached signed snapshot was reused: %v", err)
	}
}

// An attacker or damaged process can alter both parsed state and its adjacent
// digest fields. Reverification must compare those fields with the signed bytes.
func TestIngestFallbackRejectsSelfConsistentForgedCachedState(t *testing.T) {
	_, privateKey, encodedKey := newSnyferTestKeys(t)
	now := time.Now().UTC().Truncate(time.Second)
	source := signedTestSource(encodedKey)
	source.URL = "https://127.0.0.1/list.txt"
	root := t.TempDir()
	body := signedSnyferFixture(t, privateKey, now.Add(-time.Minute), []string{"a.example"})
	seedSignedSourceState(t, root, source, body, now.Add(-30*time.Second))

	state, err := LoadSourceState(root, source.ID)
	if err != nil { t.Fatal(err) }
	state.Parsed.Domains = []string{"evil.example"}
	state.Parsed.Stats = ParseStats{InputEntries: 1, UniqueEntries: 1}
	forgedDigest := sha256.Sum256([]byte("evil.example\n"))
	state.Verification.DomainsSHA256 = hex.EncodeToString(forgedDigest[:])
	encoded, err := json.Marshal(state)
	if err != nil { t.Fatal(err) }
	statePath := filepath.Join(root, "state", "sources", source.ID+".json")
	if err := os.WriteFile(statePath, encoded, 0o640); err != nil { t.Fatal(err) }

	// The structural state validator accepts internally consistent metadata;
	// only re-verification against the publisher's signature detects the forgery.
	if _, err := LoadSourceState(root, source.ID); err != nil {
		t.Fatalf("forged fixture should pass structural validation to exercise crypto check: %v", err)
	}
	_, err = IngestWithFallback(t.Context(), root, source, config.SourceSettings{
		FetchTimeout: "1s", MaxDownloadSizeMB: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "metadata does not match the signed envelope") {
		t.Fatalf("self-consistent forged cached state was reused: %v", err)
	}
}
