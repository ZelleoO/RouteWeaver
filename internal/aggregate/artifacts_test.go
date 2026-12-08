package aggregate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"\n\t"strings"
	"testing"
)

func TestWriteArtifactsPublishesVersionedRelease(t *testing.T) {
	root := t.TempDir()
	result := Result{
		Domains: map[string][]string{"blocked-domains": {"example.org"}},
		Prefixes: map[string][]string{"blocked-ipv4": {"192.0.2.0/24"}},
		CanPublish: true,
	}
	written, err := WriteArtifacts(root, result)
	if err != nil { t.Fatal(err) }
	for _, path := range []string{written.ReportPath, written.AggregationPath, written.ManifestPath, filepath.Join(root, "build", "latest.json")} {
		if _, err := os.Stat(path); err != nil { t.Fatalf("expected artifact %s: %v", path, err) }
	}
	latestBytes, err := os.ReadFile(filepath.Join(root, "build", "latest.json"))
	if err != nil { t.Fatal(err) }
	var latest LatestArtifact
	if err := json.Unmarshal(latestBytes, &latest); err != nil { t.Fatal(err) }
	if latest.ReleaseDir == "" || latest.SHA256 == "" { t.Fatalf("incomplete latest pointer: %+v", latest) }
}

func TestWriteArtifactsConflictPreservesLastKnownGood(t *testing.T) {
	root := t.TempDir()
	good := Result{Domains: map[string][]string{"force-vpn": {"example.org"}}, Prefixes: map[string][]string{}, CanPublish: true}
	if _, err := WriteArtifacts(root, good); err != nil { t.Fatal(err) }
	latestPath := filepath.Join(root, "build", "latest.json")
	before, err := os.ReadFile(latestPath)
	if err != nil { t.Fatal(err) }

	bad := Result{Domains: map[string][]string{}, Prefixes: map[string][]string{}, Conflicts: []Conflict{{Kind: "domain-overlap", Entry: "example.org"}}, CanPublish: false}
	written, err := WriteArtifacts(root, bad)
	if err == nil { t.Fatal("expected unresolved conflict error") }
	if written.AggregationPath != "" { t.Fatalf("unexpected published aggregation: %+v", written) }
	after, err := os.ReadFile(latestPath)
	if err != nil { t.Fatal(err) }
	if string(before) != string(after) { t.Fatal("latest pointer changed despite unresolved conflicts") }
	if _, err := os.Stat(written.ReportPath); err != nil { t.Fatalf("conflict report was not written: %v", err) }
}

func TestWriteArtifactsUpdatesLatestPointerForNewSuccessfulBuild(t *testing.T) {
	root := t.TempDir()
	first := Result{Domains: map[string][]string{"force-vpn": {"first.example"}}, Prefixes: map[string][]string{}, CanPublish: true}
	if _, err := WriteArtifacts(root, first); err != nil { t.Fatal(err) }
	latestPath := filepath.Join(root, "build", "latest.json")
	before, err := os.ReadFile(latestPath)
	if err != nil { t.Fatal(err) }

	second := Result{Domains: map[string][]string{"force-vpn": {"second.example"}}, Prefixes: map[string][]string{}, CanPublish: true}
	if _, err := WriteArtifacts(root, second); err != nil { t.Fatal(err) }
	after, err := os.ReadFile(latestPath)
	if err != nil { t.Fatal(err) }
	if string(before) == string(after) { t.Fatal("latest pointer did not move to the new successful build") }
}

func TestWriteArtifactsWithXrayIncludesRoutingAndChecksum(t *testing.T) {
	root := t.TempDir()
	result := Result{
		Sources: []SourceInfo{{SourceID: "feed", Category: "blocked-domains", RawSHA256: "rawhash"}},
		Domains: map[string][]string{"blocked-domains": {"example.org"}},
		Prefixes: map[string][]string{}, CanPublish: true,
	}
	routing := []byte("{\"routing\":{\"domainStrategy\":\"IPIfNonMatch\"}}\n")
	written, err := WriteArtifactsWithXray(root, result, routing)
	if err != nil { t.Fatal(err) }
	got, err := os.ReadFile(written.XrayRoutingPath)
	if err != nil { t.Fatal(err) }
	if string(got) != string(routing) { t.Fatalf("Xray routing artifact mismatch: %s", got) }
	manifestBytes, err := os.ReadFile(written.ManifestPath)
	if err != nil { t.Fatal(err) }
	var manifest ArtifactManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil { t.Fatal(err) }
	sum := sha256.Sum256(routing)
	if manifest.XrayRoutingSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("wrong Xray checksum: %s", manifest.XrayRoutingSHA256)
	}
	if len(manifest.Sources) != 1 || manifest.Sources[0].SourceID != "feed" {
		t.Fatalf("source provenance missing from manifest: %+v", manifest.Sources)
	}
}

func TestWriteArtifactsReleaseIdentityIncludesXrayRouting(t *testing.T) {
	root := t.TempDir()
	result := Result{Domains: map[string][]string{"force-vpn": {"example.org"}}, Prefixes: map[string][]string{}, CanPublish: true}
	first, err := WriteArtifactsWithXray(root, result, []byte("{\"routing\":{\"domainStrategy\":\"IPOnDemand\"}}"))
	if err != nil { t.Fatal(err) }
	firstLatest, err := os.ReadFile(filepath.Join(root, "build", "latest.json"))
	if err != nil { t.Fatal(err) }
	second, err := WriteArtifactsWithXray(root, result, []byte("{\"routing\":{\"domainStrategy\":\"AsIs\"}}"))
	if err != nil { t.Fatal(err) }
	secondLatest, err := os.ReadFile(filepath.Join(root, "build", "latest.json"))
	if err != nil { t.Fatal(err) }
	if string(firstLatest) == string(secondLatest) { t.Fatal("routing-only change did not create a new release identity") }
	if first.AggregationPath == second.AggregationPath { t.Fatal("routing-only change reused the old release directory") }
}

func TestWriteArtifactsPublishesPolicyResolvedManualConflicts(t *testing.T) {
	root := t.TempDir()
	result := Result{
		Domains: map[string][]string{"force-direct": {"example.org"}},
		Prefixes: map[string][]string{},
		Conflicts: []Conflict{{Kind: "domain-overlap", Entry: "example.org", Resolved: true, WinnerCategory: "force-direct"}},
		CanPublish: true,
	}
	written, err := WriteArtifacts(root, result)
	if err != nil { t.Fatalf("resolved manual conflict should not block publication: %v", err) }
	manifestBytes, err := os.ReadFile(written.ManifestPath)
	if err != nil { t.Fatal(err) }
	var manifest ArtifactManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil { t.Fatal(err) }
	if manifest.ConflictCount != 0 || manifest.ResolvedConflictCount != 1 {
		t.Fatalf("unexpected conflict counts in manifest: %+v", manifest)
	}
}
