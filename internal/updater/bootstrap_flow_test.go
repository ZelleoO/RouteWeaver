//go:build !windows

// The first-install bootstrap is Linux-only and uses Unix directory fsync
// semantics; keep its filesystem integration tests on Unix runners.
package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type bootstrapRoundTripper func(*http.Request) (*http.Response, error)

func (f bootstrapRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func bootstrapResponse(request *http.Request, status int, body []byte) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status: fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header: make(http.Header),
		Body: io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Request: request,
	}
}

func makeBootstrapArchive(t *testing.T, version, arch string) []byte {
	t.Helper()
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	tw := tar.NewWriter(gz)
	name := fmt.Sprintf("routeweaver-%s-linux-%s/routeweaver", version, arch)
	payload := []byte("verified-routeweaver-cli")
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(payload)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

func TestBootstrapWithVerifierInstallsOnlyAfterProvenancePasses(t *testing.T) {
	const repository = "owner/repo"
	const version = "v1.2.3"
	const assetName = "routeweaver-v1.2.3-linux-amd64.tar.gz"
	archive := makeBootstrapArchive(t, version, "amd64")
	digest := sha256.Sum256(archive)
	checksums := []byte(hex.EncodeToString(digest[:]) + "  " + assetName + "\n")
	release := Release{
		TagName: version,
		Assets: []Asset{
			{Name: assetName, Size: int64(len(archive)), BrowserDownloadURL: "https://github.com/" + repository + "/releases/download/" + version + "/" + assetName},
			{Name: "SHA256SUMS", Size: int64(len(checksums)), BrowserDownloadURL: "https://github.com/" + repository + "/releases/download/" + version + "/SHA256SUMS"},
		},
	}
	releaseJSON, err := json.Marshal(release)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: bootstrapRoundTripper(func(request *http.Request) (*http.Response, error) {
		switch request.URL.String() {
		case apiBase + "/repos/" + repository + "/releases/latest":
			return bootstrapResponse(request, http.StatusOK, releaseJSON), nil
		case "https://github.com/" + repository + "/releases/download/" + version + "/" + assetName:
			return bootstrapResponse(request, http.StatusOK, archive), nil
		case "https://github.com/" + repository + "/releases/download/" + version + "/SHA256SUMS":
			return bootstrapResponse(request, http.StatusOK, checksums), nil
		default:
			return nil, fmt.Errorf("unexpected request URL %s", request.URL)
		}
	})}
	destination := filepath.Join(t.TempDir(), "bin", "routeweaver")
	if err := os.Mkdir(filepath.Dir(destination), 0o700); err != nil {
		t.Fatal(err)
	}
	verified := false
	gotVersion, err := bootstrapWithVerifier(context.Background(), repository, destination, "linux", "amd64", client,
		func(_ context.Context, _ *http.Client, gotRepository, gotTag, gotAsset string, gotDigest []byte) error {
			verified = true
			if gotRepository != repository || gotTag != version || gotAsset != assetName || !bytes.Equal(gotDigest, digest[:]) {
				return fmt.Errorf("unexpected provenance verification inputs")
			}
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if !verified || gotVersion != version {
		t.Fatalf("verified=%t version=%q", verified, gotVersion)
	}
	installed, err := os.ReadFile(destination)
	if err != nil || string(installed) != "verified-routeweaver-cli" {
		t.Fatalf("installed bytes=%q err=%v", installed, err)
	}
}

func TestBootstrapWithVerifierRejectsProvenanceBeforeWriting(t *testing.T) {
	const repository = "owner/repo"
	const version = "v1.2.3"
	const assetName = "routeweaver-v1.2.3-linux-amd64.tar.gz"
	archive := makeBootstrapArchive(t, version, "amd64")
	digest := sha256.Sum256(archive)
	checksums := []byte(hex.EncodeToString(digest[:]) + "  " + assetName + "\n")
	release := Release{TagName: version, Assets: []Asset{
		{Name: assetName, Size: int64(len(archive)), BrowserDownloadURL: "https://github.com/" + repository + "/releases/download/" + version + "/" + assetName},
		{Name: "SHA256SUMS", Size: int64(len(checksums)), BrowserDownloadURL: "https://github.com/" + repository + "/releases/download/" + version + "/SHA256SUMS"},
	}}
	releaseJSON, _ := json.Marshal(release)
	client := &http.Client{Transport: bootstrapRoundTripper(func(request *http.Request) (*http.Response, error) {
		switch request.URL.String() {
		case apiBase + "/repos/" + repository + "/releases/latest":
			return bootstrapResponse(request, http.StatusOK, releaseJSON), nil
		case "https://github.com/" + repository + "/releases/download/" + version + "/" + assetName:
			return bootstrapResponse(request, http.StatusOK, archive), nil
		case "https://github.com/" + repository + "/releases/download/" + version + "/SHA256SUMS":
			return bootstrapResponse(request, http.StatusOK, checksums), nil
		default:
			return nil, fmt.Errorf("unexpected request URL %s", request.URL)
		}
	})}
	destination := filepath.Join(t.TempDir(), "routeweaver")
	_, err := bootstrapWithVerifier(context.Background(), repository, destination, "linux", "amd64", client,
		func(context.Context, *http.Client, string, string, string, []byte) error {
			return fmt.Errorf("test provenance rejection")
		})
	if err == nil || !strings.Contains(err.Error(), "provenance verification failed") {
		t.Fatalf("expected provenance rejection, got %v", err)
	}
	if _, statErr := os.Lstat(destination); !os.IsNotExist(statErr) {
		t.Fatalf("destination was written despite provenance failure: %v", statErr)
	}
}
