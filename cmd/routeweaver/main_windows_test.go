//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/updater"
)

type updaterTestRoundTripper func(*http.Request) (*http.Response, error)

func (fn updaterTestRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

type updaterTestRelease struct {
	TagName string             `json:"tag_name"`
	Assets  []updaterTestAsset `json:"assets"`
}

type updaterTestAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type updaterTestResult struct {
	Status string `json:"status"`
	Action string `json:"action"`
	Error  string `json:"error,omitempty"`
}

// The child process exercises the same self-update handler called by main.
// Its injected HTTP transport supplies a deterministic, checksum-verified
// release fixture; the real Windows helper still replaces the staged EXE.
func TestWindowsSelfUpdateChildProcess(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_SELF_UPDATE_CHILD") != "1" {
		return
	}
	target := os.Getenv("ROUTEWEAVER_SELF_UPDATE_TARGET")
	newBinaryPath := os.Getenv("ROUTEWEAVER_SELF_UPDATE_NEW_BINARY")
	newBinary, err := os.ReadFile(newBinaryPath)
	if err != nil {
		t.Fatal(err)
	}
	helperPath := os.Getenv("ROUTEWEAVER_SELF_UPDATE_HELPER")
	helperBinary, err := os.ReadFile(helperPath)
	if err != nil {
		t.Fatal(err)
	}

	var archive bytes.Buffer
	zipWriter := zip.NewWriter(&archive)
	archiveName := fmt.Sprintf("routeweaver-v1.2.0-windows-%s/routeweaver.exe", runtime.GOARCH)
	entry, err := zipWriter.Create(archiveName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(newBinary); err != nil {
		t.Fatal(err)
	}
	helperEntry, err := zipWriter.Create(fmt.Sprintf("routeweaver-v1.2.0-windows-%s/routeweaver-update-helper.exe", runtime.GOARCH))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := helperEntry.Write(helperBinary); err != nil {
		t.Fatal(err)
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}

	archiveBytes := archive.Bytes()
	assetName := fmt.Sprintf("routeweaver-v1.2.0-windows-%s.zip", runtime.GOARCH)
	archiveURL := "https://github.com/acme/RouteWeaver/releases/download/v1.2.0/" + assetName
	checksumURL := "https://github.com/acme/RouteWeaver/releases/download/v1.2.0/SHA256SUMS"
	digest := sha256.Sum256(archiveBytes)
	checksumBytes := []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(digest[:]), assetName))
	releaseBytes, err := json.Marshal(updaterTestRelease{
		TagName: "v1.2.0",
		Assets: []updaterTestAsset{
			{Name: assetName, Size: int64(len(archiveBytes)), BrowserDownloadURL: archiveURL},
			{Name: "SHA256SUMS", Size: int64(len(checksumBytes)), BrowserDownloadURL: checksumURL},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	apiURL := "https://api.github.com/repos/acme/RouteWeaver/releases/latest"
	client := &http.Client{Transport: updaterTestRoundTripper(func(request *http.Request) (*http.Response, error) {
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
		return &http.Response{
			StatusCode: http.StatusOK,
			Status: "200 OK",
			Header: make(http.Header),
			Body: io.NopCloser(bytes.NewReader(body)),
			ContentLength: int64(len(body)),
			Request: request,
		}, nil
	})}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var output bytes.Buffer
	testInstaller := func(ctx context.Context, repository, currentVersion, executablePath, goos, goarch string, client *http.Client) error {
		return updater.InstallWithVerifier(ctx, repository, currentVersion, executablePath, goos, goarch, client,
			func(context.Context, *http.Client, string, string, string, []byte) error { return nil })
	}
	if err := runSelfUpdateWithInstaller(ctx, "acme/RouteWeaver", "v1.1.0", target, "windows", runtime.GOARCH, client, &output, testInstaller); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "Windows update staged") {
		t.Fatalf("self-update handler did not report scheduled Windows replacement: %q", output.String())
	}
}

func TestWindowsSelfUpdateAndRollbackProcessLifecycle(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_SELF_UPDATE_CHILD") == "1" {
		return
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	oldBinary := filepath.Join(root, "routeweaver-old.exe")
	newBinary := filepath.Join(root, "routeweaver-new.exe")
	target := filepath.Join(root, "routeweaver.exe")
	helper := filepath.Join(root, "routeweaver-update-helper.exe")

	build := func(version, output, packagePath string) {
		t.Helper()
		command := exec.Command("go", "build", "-trimpath", "-ldflags", "-X main.version="+version, "-o", output, packagePath)
		command.Dir = repoRoot
		if data, err := command.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", packagePath, err, data)
		}
	}
	build("v1.1.0", oldBinary, "./cmd/routeweaver")
	build("v1.2.0", newBinary, "./cmd/routeweaver")
	helperBuild := exec.Command("go", "build", "-trimpath", "-o", helper, "./cmd/routeweaver-update-helper")
	helperBuild.Dir = repoRoot
	if data, err := helperBuild.CombinedOutput(); err != nil {
		t.Fatalf("build Windows update helper: %v\n%s", err, data)
	}

	oldBytes, err := os.ReadFile(oldBinary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, oldBytes, 0o755); err != nil {
		t.Fatal(err)
	}

	child := exec.Command(os.Args[0], "-test.run=^TestWindowsSelfUpdateChildProcess$")
	child.Env = append(os.Environ(),
		"ROUTEWEAVER_SELF_UPDATE_CHILD=1",
		"ROUTEWEAVER_SELF_UPDATE_TARGET="+target,
		"ROUTEWEAVER_SELF_UPDATE_NEW_BINARY="+newBinary,
		"ROUTEWEAVER_SELF_UPDATE_HELPER="+helper,
	)
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("self-update child process failed: %v\n%s", err, output)
	}

	resultPath := target + ".update-result.json"
	waitForWindowsUpdaterResult(t, resultPath, "install")
	if output, err := exec.Command(target, "version").CombinedOutput(); err != nil || strings.TrimSpace(string(output)) != "RouteWeaver v1.2.0" {
		t.Fatalf("self-update did not install the new CLI: err=%v output=%s", err, output)
	}
	backupBytes, err := os.ReadFile(target + ".previous")
	if err != nil {
		t.Fatalf("self-update did not preserve the previous CLI: %v", err)
	}
	if !bytes.Equal(backupBytes, oldBytes) {
		t.Fatal("self-update backup differs from the original CLI executable")
	}

	rollback := exec.Command(target, "rollback-self-update")
	if output, err := rollback.CombinedOutput(); err != nil {
		t.Fatalf("actual CLI rollback-self-update command failed: %v\n%s", err, output)
	}
	waitForWindowsUpdaterResult(t, resultPath, "rollback")
	if output, err := exec.Command(target, "version").CombinedOutput(); err != nil || strings.TrimSpace(string(output)) != "RouteWeaver v1.1.0" {
		t.Fatalf("CLI rollback did not restore the previous executable: err=%v output=%s", err, output)
	}
	failedImages, err := filepath.Glob(filepath.Join(root, "routeweaver-failed-*.exe"))
	if err != nil {
		t.Fatalf("find preserved failed CLI images: %v", err)
	}
	if len(failedImages) != 1 {
		t.Fatalf("CLI rollback should preserve exactly one failed CLI image, found %d: %v", len(failedImages), failedImages)
	}
	failedPath := filepath.Join(root, "routeweaver-failed.exe")
	if err := copyTestFile(failedImages[0], failedPath); err != nil {
		t.Fatalf("read preserved failed CLI image: %v", err)
	}
	if output, err := exec.Command(failedPath, "version").CombinedOutput(); err != nil || strings.TrimSpace(string(output)) != "RouteWeaver v1.2.0" {
		t.Fatalf("CLI rollback did not preserve the replaced executable: err=%v output=%s", err, output)
	}
	if _, err := os.Lstat(target + ".previous"); !os.IsNotExist(err) {
		t.Fatalf("CLI rollback did not consume the previous-version backup: %v", err)
	}
}

func waitForWindowsUpdaterResult(t *testing.T, path, expectedAction string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			var result updaterTestResult
			if decodeErr := json.Unmarshal(data, &result); decodeErr == nil {
				if result.Status == "error" {
					t.Fatalf("Windows updater helper failed during %s: %s", expectedAction, result.Error)
				}
				if result.Status == "success" && result.Action == expectedAction {
					return
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("Windows updater helper did not report successful %s within 30 seconds", expectedAction)
}

func copyTestFile(source, destination string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	return os.WriteFile(destination, data, 0o755)
}
