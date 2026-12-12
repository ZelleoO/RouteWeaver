package releasefeed

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"path/filepath"
	"testing"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
)

// TestArtifactWriterOutputCanBeDownloadedAndVerified exercises the producer
// (aggregate artifact writer) and consumer (GitHub release downloader) together.
// The HTTP transport is isolated: no real GitHub Release or production feed is used.
func TestArtifactWriterOutputCanBeDownloadedAndVerified(t *testing.T) {
	publisherRoot := t.TempDir()
	aggregation := aggregate.Result{
		Domains:    map[string][]string{"blocked-domains": {"blocked.example"}},
		Prefixes:   map[string][]string{"blocked-ipv4": {"203.0.113.0/24"}},
		CanPublish: true, CanRedistribute: true,
	}
	routing := []byte(`{"routing":{"rules":[{"domain":["geosite:ROUTEWEAVER_BLOCKED_DOMAINS"],"ip":["geoip:ROUTEWEAVER_BLOCKED_IPV4"]}]}}`)
	written, err := aggregate.WriteArtifactsWithAssets(
		publisherRoot, aggregation, routing, []byte("synthetic-geosite"), []byte("synthetic-geoip"),
	)
	if err != nil {
		t.Fatalf("publisher artifact generation failed: %v", err)
	}

	releaseDir := filepath.Dir(written.ManifestPath)
	assetPaths := map[string]string{
		"aggregation.json":   written.AggregationPath,
		"conflicts.json":     filepath.Join(releaseDir, "conflicts.json"),
		"manifest.json":      written.ManifestPath,
		"xray-routing.json":  written.XrayRoutingPath,
		"geosite.dat":        written.GeoSitePath,
		"geoip.dat":          written.GeoIPPath,
		"SHA256SUMS":         written.ChecksumsPath,
	}
	assets := make(map[string][]byte, len(assetPaths))
	for name, path := range assetPaths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read publisher asset %s: %v", name, err)
		}
		assets[name] = data
	}

	const repository = "acme/RouteWeaver"
	const tag = "routing-data-900000001-1"
	apiBody := makeReleaseList(t, repository, tag, assets)
	consumerRoot := t.TempDir()
	installed, err := downloadLatest(context.Background(), repository, consumerRoot, testClient(apiBody, assets))
	if err != nil {
		t.Fatalf("consumer failed to install publisher output: %v", err)
	}
	if installed.Tag != tag {
		t.Fatalf("installed tag %q, want %q", installed.Tag, tag)
	}
	if installed.BundleSHA256 == "" {
		t.Fatal("consumer returned an empty bundle hash")
	}
	if installed.Files != len(assets) {
		t.Fatalf("installed %d files, want %d", installed.Files, len(assets))
	}
	if err := aggregate.VerifyLatest(consumerRoot); err != nil {
		t.Fatalf("consumer installation failed independent verification: %v", err)
	}
}

// TestSyntheticReleasePublisherDownloaderLifecycle exercises the real shell publisher
// against a fake GitHub CLI, then downloads the exact published assets through the
// production downloader. It also checks repeat update and LKG preservation on failure.
func TestSyntheticReleasePublisherDownloaderLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" { t.Skip("publisher shell lifecycle runs on Linux CI") }
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil { t.Fatal(err) }
	publisherScript := filepath.Join(repoRoot, "scripts", "publish_routing_data_release.sh")
	fakeBin := t.TempDir()
	fakeGH := filepath.Join(fakeBin, "gh")
	fakeScript := `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == "release" && "$2" == "create" ]]; then
  shift 3
  while [[ "$#" -gt 0 && "$1" != --* ]]; do
    cp "$1" "$GH_ASSET_DIR/$(basename "$1")"
    shift
  done
  exit 0
fi
if [[ "$1" == "api" ]]; then
  if [[ " $* " == *" --jq .id "* ]]; then printf "42\n"; exit 0; fi
  if [[ " $* " == *" --jq "* ]]; then printf "true\n"; exit 0; fi
  exit 0
fi
exit 2
`
	if err := os.WriteFile(fakeGH, []byte(fakeScript), 0o755); err != nil { t.Fatal(err) }
	publish := func(runID string) map[string][]byte {
		t.Helper()
		root := t.TempDir()
		aggregation := aggregate.Result{
			Domains: map[string][]string{"blocked-domains": {"blocked-" + runID + ".example"}},
			Prefixes: map[string][]string{"blocked-ipv4": {"203.0.113.0/24"}},
			CanPublish: true, CanRedistribute: true,
		}
		routing := []byte(`{"routing":{"rules":[{"domain":["geosite:ROUTEWEAVER_BLOCKED_DOMAINS"],"ip":["geoip:ROUTEWEAVER_BLOCKED_IPV4"]}]}}`)
		written, err := aggregate.WriteArtifactsWithAssets(root, aggregation, routing, []byte("synthetic-geosite-"+runID), []byte("synthetic-geoip-"+runID))
		if err != nil { t.Fatalf("build synthetic routing data: %v", err) }
		releaseDir := filepath.Dir(written.ManifestPath)
		relative, err := filepath.Rel(root, releaseDir)
		if err != nil { t.Fatal(err) }
		assetDir := t.TempDir()
		cmd := exec.Command("bash", publisherScript, filepath.ToSlash(relative))
		cmd.Dir = root
		cmd.Env = append(os.Environ(),
			"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
			"GH_ASSET_DIR="+assetDir,
			"GITHUB_REPOSITORY=acme/RouteWeaver",
			"GITHUB_RUN_ID="+runID,
			"GITHUB_RUN_ATTEMPT=1",
		)
		output, err := cmd.CombinedOutput()
		if err != nil { t.Fatalf("publish synthetic data through release script: %v\n%s", err, output) }
		entries, err := os.ReadDir(assetDir)
		if err != nil { t.Fatal(err) }
		assets := make(map[string][]byte, len(entries))
		for _, entry := range entries {
			data, err := os.ReadFile(filepath.Join(assetDir, entry.Name()))
			if err != nil { t.Fatal(err) }
			assets[entry.Name()] = data
		}
		if len(assets) < 5 { t.Fatalf("publisher transferred only %d assets", len(assets)) }
		return assets
	}
	repository := "acme/RouteWeaver"
	firstTag := "routing-data-900000001-1"
	firstAssets := publish("900000001")
	firstBody := makeReleaseList(t, repository, firstTag, firstAssets)
	consumerRoot := t.TempDir()
	firstResult, err := downloadLatest(context.Background(), repository, consumerRoot, testClient(firstBody, firstAssets))
	if err != nil { t.Fatalf("download first published bundle: %v", err) }
	if firstResult.Tag != firstTag { t.Fatalf("first installed tag %q, want %q", firstResult.Tag, firstTag) }
	if err := aggregate.VerifyLatest(consumerRoot); err != nil { t.Fatalf("first bundle failed verification: %v", err) }
	secondTag := "routing-data-900000002-1"
	secondAssets := publish("900000002")
	secondBody := makeReleaseList(t, repository, secondTag, secondAssets)
	var releases []Release
	if err := json.Unmarshal(firstBody, &releases); err != nil { t.Fatal(err) }
	var secondReleases []Release
	if err := json.Unmarshal(secondBody, &secondReleases); err != nil { t.Fatal(err) }
	releases = append(releases, secondReleases...)
	combinedBody, err := json.Marshal(releases)
	if err != nil { t.Fatal(err) }
	secondResult, err := downloadLatest(context.Background(), repository, consumerRoot, testClient(combinedBody, secondAssets))
	if err != nil { t.Fatalf("download repeated published bundle: %v", err) }
	if secondResult.Tag != secondTag { t.Fatalf("repeat update selected %q, want %q", secondResult.Tag, secondTag) }
	if err := aggregate.VerifyLatest(consumerRoot); err != nil { t.Fatalf("updated bundle failed verification: %v", err) }
	latestPath := filepath.Join(consumerRoot, "build", "latest.json")
	beforeFailure, err := os.ReadFile(latestPath)
	if err != nil { t.Fatal(err) }
	thirdTag := "routing-data-900000003-1"
	thirdAssets := publish("900000003")
	tampered := make(map[string][]byte, len(thirdAssets))
	for name, data := range thirdAssets { tampered[name] = append([]byte(nil), data...) }
	asset := tampered["xray-routing.json"]
	asset[len(asset)-1] ^= 0xff
	tampered["xray-routing.json"] = asset
	thirdBody := makeReleaseList(t, repository, thirdTag, thirdAssets)
	var allReleases []Release
	if err := json.Unmarshal(combinedBody, &allReleases); err != nil { t.Fatal(err) }
	var thirdReleases []Release
	if err := json.Unmarshal(thirdBody, &thirdReleases); err != nil { t.Fatal(err) }
	allReleases = append(allReleases, thirdReleases...)
	failedBody, err := json.Marshal(allReleases)
	if err != nil { t.Fatal(err) }
	if _, err := downloadLatest(context.Background(), repository, consumerRoot, testClient(failedBody, tampered)); err == nil { t.Fatal("tampered newer Release was accepted") }
	afterFailure, err := os.ReadFile(latestPath)
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(afterFailure, beforeFailure) { t.Fatal("failed update changed latest pointer; LKG was not preserved") }
	if err := aggregate.VerifyLatest(consumerRoot); err != nil { t.Fatalf("LKG bundle failed verification after rejected update: %v", err) }
}
