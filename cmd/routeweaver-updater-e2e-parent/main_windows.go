//go:build windows

// Test-only executable used by the Windows updater E2E. It exercises the
// production install/rollback implementation with a deterministic provenance
// verifier, while acting as the executable image replaced after process exit.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"

	"github.com/ZelleoO/RouteWeaver/internal/updater"
)

var version = "old"

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type release struct {
	TagName string  `json:"tag_name"`
	Assets  []asset `json:"assets"`
}
type asset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "--install" {
		if err := install(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--rollback" {
		err := updater.Rollback(mustExecutable())
		if errors.Is(err, updater.ErrUpdateScheduled) {
			return
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	fmt.Fprintln(os.Stderr, "usage: updater-e2e-parent --version | --install <replacement-exe> | --rollback")
	os.Exit(2)
}

func mustExecutable() string {
	path, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return path
}

func install(replacementPath string) error {
	replacement, err := os.ReadFile(replacementPath)
	if err != nil {
		return fmt.Errorf("read replacement binary: %w", err)
	}
	var archive bytes.Buffer
	zipWriter := zip.NewWriter(&archive)
	archiveRoot := fmt.Sprintf("routeweaver-v1.2.0-windows-%s/", runtime.GOARCH)
	helperPath := os.Getenv("ROUTEWEAVER_UPDATER_E2E_NEW_HELPER")
	if helperPath == "" {
		helperPath = filepath.Join(filepath.Dir(mustExecutable()), "routeweaver-update-helper.exe")
	}
	helperBytes, err := os.ReadFile(helperPath)
	if err != nil {
		return fmt.Errorf("read installed helper for release fixture: %w", err)
	}
	entries := map[string][]byte{
		archiveRoot + "routeweaver.exe":               replacement,
		archiveRoot + "routeweaver-update-helper.exe": helperBytes,
	}
	for name, data := range entries {
		header := &zip.FileHeader{Name: name}
		header.SetMode(0o755)
		entry, err := zipWriter.CreateHeader(header)
		if err != nil {
			return err
		}
		if _, err := entry.Write(data); err != nil {
			return err
		}
	}
	if err := zipWriter.Close(); err != nil {
		return err
	}
	archiveBytes := archive.Bytes()
	archiveFile := fmt.Sprintf("routeweaver-v1.2.0-windows-%s.zip", runtime.GOARCH)
	archiveURL := "https://github.com/acme/RouteWeaver/releases/download/v1.2.0/" + archiveFile
	checksumURL := "https://github.com/acme/RouteWeaver/releases/download/v1.2.0/SHA256SUMS"
	digest := sha256.Sum256(archiveBytes)
	checksumBytes := []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(digest[:]), archiveFile))
	releaseBytes, err := json.Marshal(release{TagName: "v1.2.0", Assets: []asset{
		{Name: archiveFile, Size: int64(len(archiveBytes)), BrowserDownloadURL: archiveURL},
		{Name: "SHA256SUMS", Size: int64(len(checksumBytes)), BrowserDownloadURL: checksumURL},
	}})
	if err != nil {
		return err
	}
	apiURL := "https://api.github.com/repos/acme/RouteWeaver/releases/latest"
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var body []byte
		switch request.URL.String() {
		case apiURL:
			body = releaseBytes
		case archiveURL:
			body = archiveBytes
		case checksumURL:
			body = checksumBytes
		default:
			return nil, fmt.Errorf("unexpected updater request URL %s", request.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: request}, nil
	})}
	ctx, cancel := context.WithTimeout(context.Background(), 30_000_000_000)
	defer cancel()
	err = updater.InstallWithVerifier(ctx, "acme/RouteWeaver", "v1.1.0", mustExecutable(), "windows", runtime.GOARCH, client,
		func(context.Context, *http.Client, string, string, string, []byte) error { return nil })
	if errors.Is(err, updater.ErrUpdateScheduled) {
		return nil
	}
	return err
}
