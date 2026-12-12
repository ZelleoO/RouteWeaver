package releasefeed

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestDownloadLatestRejectsLocalOnlyManifest(t *testing.T) {
	assets := makeTestAssets(t)
	var meta map[string]any
	if err := json.Unmarshal(assets["manifest.json"], &meta); err != nil { t.Fatal(err) }
	meta["can_redistribute"] = false
	manifestBytes, err := json.Marshal(meta)
	if err != nil { t.Fatal(err) }
	assets["manifest.json"] = manifestBytes
	apiBody := makeReleaseList(t, "acme/RouteWeaver", "routing-data-17", assets)
	_, err = downloadLatest(context.Background(), "acme/RouteWeaver", t.TempDir(), testClient(apiBody, assets))
	if err == nil || !strings.Contains(err.Error(), "not publishable") {
		t.Fatalf("local-only public release should be rejected before installation, got: %v", err)
	}
}

func TestDownloadLatestFindsRoutingDataReleaseBeyondFirstPage(t *testing.T) {
	assets := makeTestAssets(t)
	firstPage := make([]Release, 100)
	for i := range firstPage {
		firstPage[i] = Release{TagName: fmt.Sprintf("v0.%d.0", i)}
	}
	secondPage := []Release{releaseWithAssets("acme/RouteWeaver", "routing-data-19-1", assets)}
	firstBody, err := json.Marshal(firstPage)
	if err != nil { t.Fatal(err) }
	secondBody, err := json.Marshal(secondPage)
	if err != nil { t.Fatal(err) }
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "api.github.com" {
			var body []byte
			switch request.URL.Query().Get("page") {
			case "1": body = firstBody
			case "2": body = secondBody
			default: body = []byte("[]")
			}
			return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: request}, nil
		}
		if request.URL.Host == "github.com" {
			name := filepath.Base(request.URL.Path)
			body, ok := assets[name]
			if !ok { return nil, io.EOF }
			return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: request}, nil
		}
		return nil, io.EOF
	})}
	root := t.TempDir()
	result, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, client)
	if err != nil { t.Fatalf("downloadLatest failed across pages: %v", err) }
	if result.Tag != "routing-data-19-1" { t.Fatalf("selected %q, want routing-data-19-1", result.Tag) }
	if err := aggregate.VerifyLatest(root); err != nil { t.Fatalf("downloaded paginated bundle failed verification: %v", err) }
}

func TestDownloadLatestVerifiesAndPublishesBundle(t *testing.T) {
	assets := makeTestAssets(t)
	apiBody := makeReleaseList(t, "acme/RouteWeaver", "routing-data-17", assets)
	client := testClient(apiBody, assets)
	root := t.TempDir()

	result, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, client)
	if err != nil {
		t.Fatalf("downloadLatest failed: %v", err)
	}
	if result.Tag != "routing-data-17" || result.Files != len(assets) {
		t.Fatalf("unexpected result: %+v", result)
	}
	if err := aggregate.VerifyLatest(root); err != nil {
		t.Fatalf("downloaded bundle did not pass verification: %v", err)
	}
	for name := range assets {
		path := filepath.Join(root, "build", "releases", result.BundleSHA256, name)
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("asset %s was not published: %v", name, err)
		}
	}
}

func TestDownloadLatestDoesNotPublishTamperedBundle(t *testing.T) {
	assets := makeTestAssets(t)
	tampered := append([]byte(nil), assets["geoip.dat"]...)
	tampered[len(tampered)-1] ^= 0xff
	assets["geoip.dat"] = tampered
	apiBody := makeReleaseList(t, "acme/RouteWeaver", "routing-data-17", assets)
	root := t.TempDir()

	_, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(apiBody, assets))
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch, got: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "build", "latest.json")); !os.IsNotExist(err) {
		t.Fatalf("latest pointer must not be published after verification failure: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "build", "releases"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("unverified release directory was published: %v", entries)
	}
}

func TestNewestDataReleaseSkipsCLIAndPrereleaseTags(t *testing.T) {
	selected, err := newestDataRelease([]Release{
		{TagName: "v1.0.0"},
		{TagName: "routing-data-20", Prerelease: true},
		{TagName: "routing-data-18"},
		{TagName: "routing-data-19"},
		{TagName: "routing-data-invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if selected.TagName != "routing-data-19" {
		t.Fatalf("selected %q, want routing-data-19", selected.TagName)
	}
}

func TestNewestDataReleaseOrdersWorkflowAttempts(t *testing.T) {
	selected, err := newestDataRelease([]Release{
		{TagName: "routing-data-48250608406-1"},
		{TagName: "routing-data-48250608406-2"},
		{TagName: "routing-data-48250608405-9"},
		{TagName: "routing-data-48250608407-1"},
		{TagName: "routing-data-48250608408-0"},
		{TagName: "routing-data-invalid-3"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if selected.TagName != "routing-data-48250608407-1" {
		t.Fatalf("selected %q, want latest valid workflow run", selected.TagName)
	}

	selected, err = newestDataRelease([]Release{
		{TagName: "routing-data-48250608406-1"},
		{TagName: "routing-data-48250608406-3"},
		{TagName: "routing-data-48250608406-2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if selected.TagName != "routing-data-48250608406-3" {
		t.Fatalf("selected %q, want latest attempt for the same run", selected.TagName)
	}
}

func TestValidateAssetsRejectsUntrustedURL(t *testing.T) {
	tests := []struct {
		name string
		url string
	}{
		{name: "untrusted host", url: "https://evil.example/geoip.dat"},
		{name: "wrong asset path", url: "https://github.com/acme/RouteWeaver/releases/download/routing-data-17/other.dat"},
		{name: "nonstandard port", url: "https://github.com:444/acme/RouteWeaver/releases/download/routing-data-17/geoip.dat"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assets := makeTestAssets(t)
			release := releaseWithAssets("acme/RouteWeaver", "routing-data-17", assets)
			for i := range release.Assets {
				if release.Assets[i].Name == "geoip.dat" {
					release.Assets[i].BrowserDownloadURL = test.url
				}
			}
			if _, err := validateAssets("acme/RouteWeaver", release); err == nil {
				t.Fatal("unsafe asset URL was accepted")
			}
		})
	}
}

func TestDownloadLatestRefusesExistingCorruptContentAddressedDirectory(t *testing.T) {
	assets := makeTestAssets(t)
	var meta manifest
	if err := json.Unmarshal(assets["manifest.json"], &meta); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	releaseDir := filepath.Join(root, "build", "releases", meta.BundleSHA256)
	if err := os.MkdirAll(releaseDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(releaseDir, "unexpected.txt"), []byte("not part of bundle"), 0o640); err != nil {
		t.Fatal(err)
	}

	apiBody := makeReleaseList(t, "acme/RouteWeaver", "routing-data-17", assets)
	_, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(apiBody, assets))
	if err == nil || !strings.Contains(err.Error(), "different or unverified contents") {
		t.Fatalf("expected corrupt existing directory to be rejected, got: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "build", "latest.json")); !os.IsNotExist(err) {
		t.Fatalf("corrupt existing directory must not advance latest pointer: %v", err)
	}
	if _, err := os.Stat(filepath.Join(releaseDir, "unexpected.txt")); err != nil {
		t.Fatalf("existing directory was unexpectedly modified: %v", err)
	}
}

func TestDownloadLatestRecoversAfterPointerPublicationFailure(t *testing.T) {
	assets := makeTestAssets(t)
	apiBody := makeReleaseList(t, "acme/RouteWeaver", "routing-data-17", assets)
	root := t.TempDir()
	buildDir := filepath.Join(root, "build")
	if err := os.MkdirAll(filepath.Join(buildDir, "releases"), 0o750); err != nil {
		t.Fatal(err)
	}
	latestPath := filepath.Join(buildDir, "latest.json")
	if err := os.Mkdir(latestPath, 0o750); err != nil {
		t.Fatal(err)
	}

	client := testClient(apiBody, assets)
	if _, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, client); err == nil || !strings.Contains(err.Error(), "latest pointer is not a regular file") {
		t.Fatalf("expected pointer publication failure, got: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(buildDir, "releases"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("verified content-addressed directory should remain for recovery; entries=%d err=%v", len(entries), err)
	}
	if err := os.Remove(latestPath); err != nil {
		t.Fatal(err)
	}

	result, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, client)
	if err != nil {
		t.Fatalf("retry did not recover the verified staged release: %v", err)
	}
	if result.Tag != "routing-data-17" {
		t.Fatalf("unexpected recovered release: %+v", result)
	}
	if err := aggregate.VerifyLatest(root); err != nil {
		t.Fatalf("recovered latest pointer does not verify: %v", err)
	}
}

func TestDownloadLatestPreservesLKGWhenOptionalAssetDownloadFails(t *testing.T) {
	goodAssets := makeTestAssets(t)
	goodAPI := makeReleaseList(t, "acme/RouteWeaver", "routing-data-17", goodAssets)
	root := t.TempDir()
	if _, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(goodAPI, goodAssets)); err != nil {
		t.Fatalf("install initial LKG: %v", err)
	}
	latestPath := filepath.Join(root, "build", "latest.json")
	before, err := os.ReadFile(latestPath)
	if err != nil {
		t.Fatal(err)
	}

	newAssets := makeTestAssets(t)
	newAPI := makeReleaseList(t, "acme/RouteWeaver", "routing-data-18", newAssets)
	base := testClient(newAPI, newAssets)
	failingClient := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "github.com" && strings.HasSuffix(request.URL.Path, "/geoip.dat") {
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Status: "503 Service Unavailable",
				Header: make(http.Header),
				Body: io.NopCloser(strings.NewReader("temporarily unavailable")),
				ContentLength: int64(len("temporarily unavailable")),
				Request: request,
			}, nil
		}
		return base.Transport.RoundTrip(request)
	})}

	if _, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, failingClient); err == nil || !strings.Contains(err.Error(), "download geoip.dat") {
		t.Fatalf("expected optional GeoIP download failure, got: %v", err)
	}
	after, err := os.ReadFile(latestPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("failed optional asset download changed the last-known-good pointer")
	}
	if err := aggregate.VerifyLatest(root); err != nil {
		t.Fatalf("last-known-good bundle was damaged after optional asset failure: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "build", "releases"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("failed download left a partial release directory: got %d directories, want 1", len(entries))
	}
}

func TestDownloadLatestPreservesExistingLastKnownGood(t *testing.T) {
	goodAssets := makeTestAssets(t)
	goodAPI := makeReleaseList(t, "acme/RouteWeaver", "routing-data-17", goodAssets)
	root := t.TempDir()
	if _, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(goodAPI, goodAssets)); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, "build", "latest.json"))
	if err != nil {
		t.Fatal(err)
	}

	badAssets := makeTestAssets(t)
	badAssets["manifest.json"] = []byte("{broken")
	badAPI := makeReleaseList(t, "acme/RouteWeaver", "routing-data-18", badAssets)
	if _, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(badAPI, badAssets)); err == nil {
		t.Fatal("invalid manifest unexpectedly passed")
	}
	after, err := os.ReadFile(filepath.Join(root, "build", "latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("failed update changed the last-known-good pointer")
	}
	if err := aggregate.VerifyLatest(root); err != nil {
		t.Fatalf("last-known-good bundle was damaged: %v", err)
	}
}

func TestDownloadLatestInstallsSuccessiveReleasesAndKeepsLKGOnFailure(t *testing.T) {
	root := t.TempDir()
	firstAssets := makeTestAssetsWithDomain(t, "first.example")
	firstAPI := makeReleaseList(t, "acme/RouteWeaver", "routing-data-17-1", firstAssets)
	first, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(firstAPI, firstAssets))
	if err != nil { t.Fatalf("install first release: %v", err) }
	if err := aggregate.VerifyLatest(root); err != nil { t.Fatalf("verify first release: %v", err) }

	secondAssets := makeTestAssetsWithDomain(t, "second.example")
	secondAPI := makeReleaseList(t, "acme/RouteWeaver", "routing-data-18-1", secondAssets)
	second, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(secondAPI, secondAssets))
	if err != nil { t.Fatalf("install second release: %v", err) }
	if second.BundleSHA256 == first.BundleSHA256 { t.Fatal("distinct source data unexpectedly produced the same bundle hash") }
	if err := aggregate.VerifyLatest(root); err != nil { t.Fatalf("verify second release: %v", err) }
	latestPath := filepath.Join(root, "build", "latest.json")
	before, err := os.ReadFile(latestPath)
	if err != nil { t.Fatal(err) }

	badAssets := makeTestAssetsWithDomain(t, "third.example")
	badAssets["manifest.json"] = []byte("{broken")
	badAPI := makeReleaseList(t, "acme/RouteWeaver", "routing-data-19-1", badAssets)
	if _, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(badAPI, badAssets)); err == nil {
		t.Fatal("invalid third release unexpectedly replaced the current bundle")
	}
	after, err := os.ReadFile(latestPath)
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(before, after) { t.Fatal("failed third update changed the last-known-good pointer") }
	if err := aggregate.VerifyLatest(root); err != nil { t.Fatalf("last-known-good bundle failed verification after rejected update: %v", err) }
	if _, err := os.Stat(filepath.Join(root, "build", "releases", first.BundleSHA256)); err != nil {
		t.Fatalf("previous successful release directory was not retained: %v", err)
	}
}

func makeTestAssets(t *testing.T) map[string][]byte {
	return makeTestAssetsWithDomain(t, "blocked.example")
}

func makeTestAssetsWithDomain(t *testing.T, domain string) map[string][]byte {
	t.Helper()
	root := t.TempDir()
	result := aggregate.Result{
		Domains: map[string][]string{"blocked-domains": {domain}},
		Prefixes: map[string][]string{"blocked-ipv4": {"203.0.113.0/24"}},
		CanPublish: true, CanRedistribute: true,
	}
	written, err := aggregate.WriteArtifactsWithAssets(root, result, []byte(`{"routing":{}}`), []byte("geosite-test"), []byte("geoip-test"))
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{
		"aggregation.json": written.AggregationPath,
		"conflicts.json": filepath.Join(filepath.Dir(written.ManifestPath), "conflicts.json"),
		"manifest.json": written.ManifestPath,
		"xray-routing.json": written.XrayRoutingPath,
		"geosite.dat": written.GeoSitePath,
		"geoip.dat": written.GeoIPPath,
		"SHA256SUMS": written.ChecksumsPath,
	}
	assets := make(map[string][]byte, len(paths))
	for name, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read fixture asset %s: %v", name, err)
		}
		assets[name] = data
	}
	return assets
}

func makeReleaseList(t *testing.T, repository, tag string, assets map[string][]byte) []byte {
	t.Helper()
	release := releaseWithAssets(repository, tag, assets)
	encoded, err := json.Marshal([]Release{release, {TagName: "v1.0.0"}})
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func releaseWithAssets(repository, tag string, assets map[string][]byte) Release {
	release := Release{TagName: tag}
	names := append(append([]string(nil), requiredAssets...), optionalAssets...)
	for _, name := range names {
		data, exists := assets[name]
		if !exists {
			continue
		}
		release.Assets = append(release.Assets, ReleaseAsset{
			Name: name,
			Size: int64(len(data)),
			BrowserDownloadURL: "https://github.com/" + repository + "/releases/download/" + tag + "/" + name,
		})
	}
	return release
}

func testClient(apiBody []byte, assets map[string][]byte) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var body []byte
		switch {
		case request.URL.Host == "api.github.com":
			body = apiBody
		case request.URL.Host == "github.com":
			name := filepath.Base(request.URL.Path)
			var ok bool
			body, ok = assets[name]
			if !ok {
				return nil, io.EOF
			}
		default:
			return nil, io.EOF
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Status: "200 OK",
			Header: make(http.Header),
			Body: io.NopCloser(bytes.NewReader(body)),
			ContentLength: int64(len(body)),
			Request: request,
		}, nil
	})}
}


func TestDownloadLatestVerifiesRepeatedBundleBeforeReuse(t *testing.T) {
	goodAssets := makeTestAssets(t)
	root := t.TempDir()
	goodAPI := makeReleaseList(t, "acme/RouteWeaver", "routing-data-17", goodAssets)
	if _, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(goodAPI, goodAssets)); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, "build", "latest.json"))
	if err != nil {
		t.Fatal(err)
	}

	tampered := makeTestAssets(t)
	tampered["geoip.dat"][len(tampered["geoip.dat"])-1] ^= 0xff
	tamperedAPI := makeReleaseList(t, "acme/RouteWeaver", "routing-data-18", tampered)
	if _, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(tamperedAPI, tampered)); err == nil {
		t.Fatal("corrupted repeated bundle unexpectedly passed verification")
	}
	after, err := os.ReadFile(filepath.Join(root, "build", "latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("invalid repeated bundle changed the last-known-good pointer")
	}
}


func TestDownloadLatestFailsWhenNoRoutingDataReleaseExists(t *testing.T) {
	apiBody, err := json.Marshal([]Release{{TagName: "v1.0.0"}})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	_, err = downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(apiBody, map[string][]byte{}))
	if err == nil || !strings.Contains(err.Error(), "no published routing-data release") {
		t.Fatalf("expected missing routing-data release error, got: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "build", "latest.json")); !os.IsNotExist(err) {
		t.Fatalf("no release must not create a latest pointer: %v", err)
	}
}

func TestHTTPClientRedirectPolicy(t *testing.T) {
	client := newHTTPClient()
	allowed, err := http.NewRequest(http.MethodGet, "https://release-assets.githubusercontent.com/asset", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CheckRedirect(allowed, nil); err != nil {
		t.Fatalf("expected GitHub asset host to be allowed: %v", err)
	}
	blocked, err := http.NewRequest(http.MethodGet, "https://attacker.example/asset", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CheckRedirect(blocked, nil); err == nil {
		t.Fatal("redirect to an untrusted host was accepted")
	}
	insecure, err := http.NewRequest(http.MethodGet, "http://github.com/asset", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CheckRedirect(insecure, nil); err == nil {
		t.Fatal("insecure HTTP redirect was accepted")
	}
	nonstandardPort, err := http.NewRequest(http.MethodGet, "https://github.com:444/asset", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CheckRedirect(nonstandardPort, nil); err == nil {
		t.Fatal("redirect to a nonstandard HTTPS port was accepted")
	}
}


func makeIPOnlyTestAssets(t *testing.T) map[string][]byte {
	t.Helper()
	root := t.TempDir()
	result := aggregate.Result{
		Prefixes: map[string][]string{"blocked-ipv4": {"203.0.113.0/24"}},
		CanPublish: true, CanRedistribute: true,
	}
	routing := []byte(`{"routing":{"rules":[{"ip":["geoip:ROUTEWEAVER_BLOCKED_IPV4"]}]}}`)
	written, err := aggregate.WriteArtifactsWithAssets(root, result, routing, nil, []byte("geoip-test"))
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{
		"aggregation.json": written.AggregationPath,
		"conflicts.json": filepath.Join(filepath.Dir(written.ManifestPath), "conflicts.json"),
		"manifest.json": written.ManifestPath,
		"xray-routing.json": written.XrayRoutingPath,
		"geoip.dat": written.GeoIPPath,
		"SHA256SUMS": written.ChecksumsPath,
	}
	assets := make(map[string][]byte, len(paths))
	for name, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read fixture asset %s: %v", name, err)
		}
		assets[name] = data
	}
	return assets
}

func TestDownloadLatestSupportsIPOnlyBundle(t *testing.T) {
	assets := makeIPOnlyTestAssets(t)
	apiBody := makeReleaseList(t, "acme/RouteWeaver", "routing-data-21", assets)
	root := t.TempDir()
	result, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(apiBody, assets))
	if err != nil {
		t.Fatalf("IP-only bundle download failed: %v", err)
	}
	if result.Files != len(assets) {
		t.Fatalf("downloaded %d files, want %d", result.Files, len(assets))
	}
	releaseDir := filepath.Join(root, "build", "releases", result.BundleSHA256)
	if _, err := os.Stat(filepath.Join(releaseDir, "geoip.dat")); err != nil {
		t.Fatalf("GeoIP asset was not downloaded: %v", err)
	}
	if _, err := os.Stat(filepath.Join(releaseDir, "geosite.dat")); !os.IsNotExist(err) {
		t.Fatalf("unexpected GeoSite asset in IP-only bundle: %v", err)
	}
	if err := aggregate.VerifyLatest(root); err != nil {
		t.Fatalf("IP-only bundle failed verification: %v", err)
	}
}


func makeGeoSiteOnlyTestAssets(t *testing.T) map[string][]byte {
	t.Helper()
	root := t.TempDir()
	result := aggregate.Result{
		Domains: map[string][]string{"blocked-domains": {"blocked.example"}},
		CanPublish: true, CanRedistribute: true,
	}
	routing := []byte(`{"routing":{"rules":[{"domain":["geosite:ROUTEWEAVER_BLOCKED_DOMAINS"]}]}}`)
	written, err := aggregate.WriteArtifactsWithAssets(root, result, routing, []byte("geosite-test"), nil)
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{
		"aggregation.json": written.AggregationPath,
		"conflicts.json": filepath.Join(filepath.Dir(written.ManifestPath), "conflicts.json"),
		"manifest.json": written.ManifestPath,
		"xray-routing.json": written.XrayRoutingPath,
		"geosite.dat": written.GeoSitePath,
		"SHA256SUMS": written.ChecksumsPath,
	}
	assets := make(map[string][]byte, len(paths))
	for name, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read fixture asset %s: %v", name, err)
		}
		assets[name] = data
	}
	return assets
}

func TestDownloadLatestSupportsGeoSiteOnlyBundle(t *testing.T) {
	assets := makeGeoSiteOnlyTestAssets(t)
	apiBody := makeReleaseList(t, "acme/RouteWeaver", "routing-data-22", assets)
	root := t.TempDir()
	result, err := downloadLatest(context.Background(), "acme/RouteWeaver", root, testClient(apiBody, assets))
	if err != nil {
		t.Fatalf("GeoSite-only bundle download failed: %v", err)
	}
	releaseDir := filepath.Join(root, "build", "releases", result.BundleSHA256)
	if _, err := os.Stat(filepath.Join(releaseDir, "geosite.dat")); err != nil {
		t.Fatalf("GeoSite asset was not downloaded: %v", err)
	}
	if _, err := os.Stat(filepath.Join(releaseDir, "geoip.dat")); !os.IsNotExist(err) {
		t.Fatalf("unexpected GeoIP asset in GeoSite-only bundle: %v", err)
	}
	if err := aggregate.VerifyLatest(root); err != nil {
		t.Fatalf("GeoSite-only bundle failed verification: %v", err)
	}
}
