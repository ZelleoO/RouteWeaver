package aggregate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	sumsBytes, err := os.ReadFile(written.ChecksumsPath)
	if err != nil { t.Fatal(err) }
	for _, line := range strings.Split(strings.TrimSpace(string(sumsBytes)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 { t.Fatalf("invalid SHA256SUMS line: %q", line) }
		fileBytes, err := os.ReadFile(filepath.Join(filepath.Dir(written.ChecksumsPath), fields[1]))
		if err != nil { t.Fatal(err) }
		fileHash := sha256.Sum256(fileBytes)
		if hex.EncodeToString(fileHash[:]) != fields[0] { t.Fatalf("checksum mismatch for %s", fields[1]) }
	}

}

func TestWriteArtifactsManifestIncludesLicenseEvidence(t *testing.T) {
	root := t.TempDir()
	commercialUseAllowed, shareAlike := true, false
	result := Result{
		Sources: []SourceInfo{{
			SourceID: "licensed-feed", Category: "blocked-domains",
			LicenseName: "CC0-1.0", LicenseURL: "https://example.org/license",
			CommercialUseAllowed: &commercialUseAllowed, ShareAlike: &shareAlike,
			LicenseEvidence: &LicenseEvidenceInfo{
				Type: "explicit-data-license", URL: "https://example.org/data-license",
				Scope: "feed-data", ReviewedAt: "2026-12-09",
			},
			RedistributionAllowed: true,
		}},
		Domains: map[string][]string{}, Prefixes: map[string][]string{}, CanPublish: true,
	}
	written, err := WriteArtifacts(root, result)
	if err != nil { t.Fatal(err) }
	data, err := os.ReadFile(written.ManifestPath)
	if err != nil { t.Fatal(err) }
	var manifest ArtifactManifest
	if err := json.Unmarshal(data, &manifest); err != nil { t.Fatal(err) }
	if len(manifest.Sources) != 1 || manifest.Sources[0].LicenseEvidence == nil {
		t.Fatalf("license evidence missing from manifest: %+v", manifest.Sources)
	}
	if manifest.Sources[0].LicenseEvidence.Scope != "feed-data" || manifest.Sources[0].LicenseEvidence.ReviewedAt != "2026-12-09" {
		t.Fatalf("license evidence changed in manifest: %+v", manifest.Sources[0].LicenseEvidence)
	}
	if manifest.Sources[0].CommercialUseAllowed == nil || !*manifest.Sources[0].CommercialUseAllowed ||
		manifest.Sources[0].ShareAlike == nil || *manifest.Sources[0].ShareAlike {
		t.Fatalf("source reuse restrictions missing from manifest: %+v", manifest.Sources[0])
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

func TestWriteArtifactsWithGeoDataPublishesAndChecksumsAssets(t *testing.T) {
	root := t.TempDir()
	result := Result{Domains: map[string][]string{"blocked-domains": {"example.org"}}, Prefixes: map[string][]string{"blocked-ipv4": {"203.0.113.0/24"}}, CanPublish: true}
	site := []byte{0x0a, 0x03, 0x0a, 0x01, 'A'}
	ip := []byte{0x0a, 0x03, 0x0a, 0x01, 'B'}
	written, err := WriteArtifactsWithAssets(root, result, []byte("{}"), site, ip)
	if err != nil { t.Fatal(err) }
	for _, item := range []struct{path string; want []byte}{{written.GeoSitePath, site}, {written.GeoIPPath, ip}} {
		got, err := os.ReadFile(item.path); if err != nil { t.Fatal(err) }
		if string(got) != string(item.want) { t.Fatalf("asset %s differs", item.path) }
	}
	sums, err := os.ReadFile(written.ChecksumsPath); if err != nil { t.Fatal(err) }
	if !strings.Contains(string(sums), "geosite.dat") || !strings.Contains(string(sums), "geoip.dat") { t.Fatalf("GeoData checksums missing: %s", sums) }
	var manifest ArtifactManifest
	manifestBytes, err := os.ReadFile(written.ManifestPath); if err != nil { t.Fatal(err) }
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil { t.Fatal(err) }
	if manifest.GeoSiteSHA256 == "" || manifest.GeoIPSHA256 == "" { t.Fatalf("GeoData hashes missing: %+v", manifest) }
}

func TestWriteArtifactsRejectsRoutingSelectorsWithoutGeoData(t *testing.T) {
	root := t.TempDir()
	result := Result{Domains: map[string][]string{}, Prefixes: map[string][]string{}, CanPublish: true}
	routing := []byte(`{"routing":{"rules":[{"domain":["geosite:ROUTEWEAVER_FORCE_VPN"],"ip":["geoip:ROUTEWEAVER_PRIVATE"]}]}}`)
	if _, err := WriteArtifactsWithXray(root, result, routing); err == nil {
		t.Fatal("expected selector-based routing without GeoData to be rejected")
	}
	if _, err := os.Stat(filepath.Join(root, "build", "latest.json")); !os.IsNotExist(err) {
		t.Fatalf("latest pointer should not be published, stat error: %v", err)
	}
}

func TestWriteArtifactsAllowsGeoSiteOnlyWhenReferenced(t *testing.T) {
	root := t.TempDir()
	result := Result{Domains: map[string][]string{}, Prefixes: map[string][]string{}, CanPublish: true}
	routing := []byte(`{"routing":{"rules":[{"domain":["geosite:ROUTEWEAVER_FORCE_VPN"]}]}}`)
	written, err := WriteArtifactsWithAssets(root, result, routing, []byte{1}, nil)
	if err != nil {
		t.Fatalf("GeoSite-only deployment should publish: %v", err)
	}
	if written.GeoSitePath == "" || written.GeoIPPath != "" {
		t.Fatalf("unexpected GeoData paths: %+v", written)
	}
	if err := VerifyLatest(root); err != nil {
		t.Fatalf("GeoSite-only release failed verification: %v", err)
	}
}

func TestWriteArtifactsAllowsGeoIPOnlyWhenReferenced(t *testing.T) {
	root := t.TempDir()
	result := Result{Domains: map[string][]string{}, Prefixes: map[string][]string{}, CanPublish: true}
	routing := []byte(`{"routing":{"rules":[{"ip":["geoip:ROUTEWEAVER_PRIVATE"]}]}}`)
	written, err := WriteArtifactsWithAssets(root, result, routing, nil, []byte{2})
	if err != nil {
		t.Fatalf("GeoIP-only deployment should publish: %v", err)
	}
	if written.GeoSitePath != "" || written.GeoIPPath == "" {
		t.Fatalf("unexpected GeoData paths: %+v", written)
	}
	if err := VerifyLatest(root); err != nil {
		t.Fatalf("GeoIP-only release failed verification: %v", err)
	}
}


func TestVerifyLatestRejectsOversizedGeoDataBeforeReading(t *testing.T) {
	root := t.TempDir()
	result := Result{Domains: map[string][]string{}, Prefixes: map[string][]string{}, CanPublish: true}
	written, err := WriteArtifactsWithAssets(root, result, []byte(`{"routing":{}}`), []byte("site"), []byte("ip"))
	if err != nil { t.Fatal(err) }
	if err := os.Truncate(written.GeoSitePath, (512<<20)+1); err != nil { t.Fatal(err) }
	sums, err := os.ReadFile(written.ChecksumsPath)
	if err != nil { t.Fatal(err) }
	lines := strings.Split(strings.TrimSpace(string(sums)), "\n")
	found := false
	for i, line := range lines {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == "geosite.dat" {
			lines[i] = strings.Repeat("0", 64) + "  geosite.dat"
			found = true
		}
	}
	if !found { t.Fatal("GeoSite checksum entry missing") }
	if err := os.WriteFile(written.ChecksumsPath, []byte(strings.Join(lines, "\n")+"\n"), 0o640); err != nil { t.Fatal(err) }
	err = VerifyLatest(root)
	if err == nil || !strings.Contains(err.Error(), "exceeds 512 MiB size limit") {
		t.Fatalf("expected oversized GeoData rejection before checksum read, got %v", err)
	}
}

func TestVerifyLatestAcceptsAndDetectsTamperedRelease(t *testing.T) {
	root := t.TempDir()
	result := Result{Domains: map[string][]string{"blocked-domains": {"example.org"}}, Prefixes: map[string][]string{"blocked-ipv4": {"203.0.113.0/24"}}, CanPublish: true}
	site, ip := []byte("geosite-data"), []byte("geoip-data")
	written, err := WriteArtifactsWithAssets(root, result, []byte(`{"routing":{}}`), site, ip)
	if err != nil { t.Fatal(err) }
	if err := VerifyLatest(root); err != nil { t.Fatalf("valid release rejected: %v", err) }
	if err := os.WriteFile(written.GeoIPPath, []byte("tampered"), 0o640); err != nil { t.Fatal(err) }
	if err := VerifyLatest(root); err == nil { t.Fatal("tampered GeoIP asset passed verification") }
}

func TestVerifyLatestRejectsModifiedLatestPointer(t *testing.T) {
	root := t.TempDir()
	result := Result{Domains: map[string][]string{}, Prefixes: map[string][]string{}, CanPublish: true}
	if _, err := WriteArtifacts(root, result); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "build", "latest.json"), []byte(`{"schema_version":"1.0","release_dir":"releases/../../outside","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`), 0o640); err != nil { t.Fatal(err) }
	if err := VerifyLatest(root); err == nil { t.Fatal("unsafe latest release path passed verification") }
}



func TestVerifyLatestRejectsUnchecksummedReleaseFile(t *testing.T) {
	root := t.TempDir()
	result := Result{Domains: map[string][]string{}, Prefixes: map[string][]string{}, CanPublish: true}
	written, err := WriteArtifacts(root, result)
	if err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(filepath.Dir(written.ManifestPath), "unexpected.txt")
	if err := os.WriteFile(extra, []byte("not covered by SHA256SUMS"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := VerifyLatest(root); err == nil || !strings.Contains(err.Error(), "unverified file") {
		t.Fatalf("expected unchecksummed file to be rejected, got: %v", err)
	}
}

func TestVerifyLatestRejectsSymlinkedReleaseFile(t *testing.T) {
	root := t.TempDir()
	result := Result{Domains: map[string][]string{"force-vpn": {"example.org"}}, Prefixes: map[string][]string{}, CanPublish: true}
	written, err := WriteArtifacts(root, result)
	if err != nil { t.Fatal(err) }

	external := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(external, []byte("{}"), 0o640); err != nil { t.Fatal(err) }
	if err := os.Remove(written.AggregationPath); err != nil { t.Fatal(err) }
	if err := os.Symlink(external, written.AggregationPath); err != nil {
		t.Skipf("symlink creation is unavailable on this platform: %v", err)
	}
	if err := VerifyLatest(root); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlinked release file to be rejected, got: %v", err)
	}
}


func TestWriteArtifactsDoesNotAdvanceLatestForCorruptExistingReleaseDirectory(t *testing.T) {
	root := t.TempDir()
	first := Result{
		Domains: map[string][]string{"force-vpn": {"first.example"}},
		Prefixes: map[string][]string{},
		CanPublish: true,
	}
	if _, err := WriteArtifacts(root, first); err != nil {
		t.Fatalf("write initial last-known-good release: %v", err)
	}
	latestPath := filepath.Join(root, "build", "latest.json")
	lastKnownGood, err := os.ReadFile(latestPath)
	if err != nil {
		t.Fatal(err)
	}

	second := Result{
		Domains: map[string][]string{"force-vpn": {"second.example"}},
		Prefixes: map[string][]string{},
		CanPublish: true,
	}
	secondArtifacts, err := WriteArtifacts(root, second)
	if err != nil {
		t.Fatalf("prepare second release fixture: %v", err)
	}
	if err := os.WriteFile(latestPath, lastKnownGood, 0o640); err != nil {
		t.Fatal(err)
	}
	unexpected := filepath.Join(filepath.Dir(secondArtifacts.ManifestPath), "unexpected.txt")
	if err := os.WriteFile(unexpected, []byte("unverified content"), 0o640); err != nil {
		t.Fatal(err)
	}

	if _, err := WriteArtifacts(root, second); err == nil || !strings.Contains(err.Error(), "unverified file") {
		t.Fatalf("expected corrupt existing release directory to block publication, got: %v", err)
	}
	after, err := os.ReadFile(latestPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(lastKnownGood) {
		t.Fatal("failed verification advanced latest pointer away from last-known-good release")
	}
	if err := VerifyLatest(root); err != nil {
		t.Fatalf("last-known-good release was not preserved: %v", err)
	}
}


func TestWriteArtifactsRejectsSymlinkedReleaseDirectoryBeforeWriting(t *testing.T) {
	root := t.TempDir()
	first := Result{
		Domains: map[string][]string{"force-vpn": {"first.example"}},
		Prefixes: map[string][]string{},
		CanPublish: true,
	}
	if _, err := WriteArtifacts(root, first); err != nil {
		t.Fatalf("write initial last-known-good release: %v", err)
	}
	latestPath := filepath.Join(root, "build", "latest.json")
	lastKnownGood, err := os.ReadFile(latestPath)
	if err != nil {
		t.Fatal(err)
	}

	second := Result{
		Domains: map[string][]string{"force-vpn": {"second.example"}},
		Prefixes: map[string][]string{},
		CanPublish: true,
	}
	secondArtifacts, err := WriteArtifacts(root, second)
	if err != nil {
		t.Fatalf("prepare second release fixture: %v", err)
	}
	if err := os.WriteFile(latestPath, lastKnownGood, 0o640); err != nil {
		t.Fatal(err)
	}
	releaseDir := filepath.Dir(secondArtifacts.ManifestPath)
	outsideDir := filepath.Join(t.TempDir(), "outside-release")
	if err := os.Rename(releaseDir, outsideDir); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(outsideDir, "sentinel.txt")
	if err := os.WriteFile(sentinel, []byte("must remain untouched"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, releaseDir); err != nil {
		t.Skipf("symlink creation is unavailable on this platform: %v", err)
	}

	if _, err := WriteArtifacts(root, second); err == nil || !strings.Contains(err.Error(), "symlinks are not allowed") {
		t.Fatalf("expected symlinked release directory to be rejected, got: %v", err)
	}
	got, err := os.ReadFile(sentinel)
	if err != nil {
		t.Fatalf("external sentinel was affected by publisher: %v", err)
	}
	if string(got) != "must remain untouched" {
		t.Fatalf("external release directory was modified: %q", got)
	}
	after, err := os.ReadFile(latestPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(lastKnownGood) {
		t.Fatal("symlink rejection changed the last-known-good pointer")
	}
	if err := VerifyLatest(root); err != nil {
		t.Fatalf("last-known-good release was not preserved: %v", err)
	}
}


func TestWriteArtifactsRejectsSymlinkedBuildDirectoryBeforeConflictReport(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	sentinel := filepath.Join(outside, "sentinel.txt")
	if err := os.WriteFile(sentinel, []byte("untouched"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "build")); err != nil {
		t.Skipf("symlink creation is unavailable on this platform: %v", err)
	}
	result := Result{
		Domains: map[string][]string{"force-vpn": {"example.org"}},
		Prefixes: map[string][]string{},
		CanPublish: true,
	}
	if _, err := WriteArtifacts(root, result); err == nil || !strings.Contains(err.Error(), "symlinks are not allowed") {
		t.Fatalf("expected symlinked build directory to be rejected, got: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "conflicts.json")); !os.IsNotExist(err) {
		t.Fatalf("publisher wrote conflict report through symlink: %v", err)
	}
	got, err := os.ReadFile(sentinel)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "untouched" {
		t.Fatalf("external build directory was modified: %q", got)
	}
}

func TestWriteArtifactsVerifiesLocalOnlyBundleWithoutRedistribution(t *testing.T) {
	root := t.TempDir()
	result := Result{
		Sources: []SourceInfo{{
			SourceID: "local-only-feed", Category: "blocked-domains",
			LocalUseAllowed: true, LocalUseEvidence: &LicenseEvidenceInfo{
				Type: "written-permission", URL: "https://example.org/terms",
				Scope: "feed-data-local-use", ReviewedAt: "2026-12-11",
			},
			RedistributionAllowed: false,
		}},
		Domains: map[string][]string{"blocked-domains": {"example.org"}},
		Prefixes: map[string][]string{},
		CanPublish: true,
		CanRedistribute: false,
	}
	written, err := WriteArtifacts(root, result)
	if err != nil { t.Fatalf("local-only artifact build failed: %v", err) }
	if err := VerifyLatest(root); err != nil {
		t.Fatalf("local-only bundle should remain locally verifiable: %v", err)
	}
	manifestBytes, err := os.ReadFile(written.ManifestPath)
	if err != nil { t.Fatal(err) }
	var manifest ArtifactManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil { t.Fatal(err) }
	if manifest.CanRedistribute {
		t.Fatal("local-only manifest was incorrectly marked redistributable")
	}
}
