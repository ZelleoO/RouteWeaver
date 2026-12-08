package aggregate

import (
	"encoding/json"
	"os"
	"path/filepath"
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
