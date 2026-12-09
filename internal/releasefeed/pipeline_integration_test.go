package releasefeed

import (
	"context"
	"os"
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
		CanPublish: true,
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
