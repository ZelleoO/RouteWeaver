package updater

import (
	"archive/tar"
	"archive/zip"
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
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func makeCLIArchive(t *testing.T, tag, goos, goarch, binaryName string, binary []byte) []byte {
	t.Helper()
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	tw := tar.NewWriter(gz)
	root := fmt.Sprintf("routeweaver-%s-%s-%s/", tag, goos, goarch)
	if err := tw.WriteHeader(&tar.Header{Name: root, Mode: 0o755, Typeflag: tar.TypeDir}); err != nil {
		t.Fatal(err)
	}
	header := &tar.Header{
		Name: fmt.Sprintf("routeweaver-%s-%s-%s/%s", tag, goos, goarch, binaryName),
		Mode: 0o755, Size: int64(len(binary)), Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(header); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(binary); err != nil {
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

func installTestClient(t *testing.T, tag string, archive, checksums []byte, checksumOverride string) *http.Client {
	return installTestClientForPlatform(t, tag, "linux", "amd64", archive, checksums, checksumOverride)
}

func installTestClientForPlatform(t *testing.T, tag, goos, goarch string, archive, checksums []byte, checksumOverride string) *http.Client {
	t.Helper()
	repo := "acme/RouteWeaver"
	ext := "tar.gz"
	if goos == "windows" {
		ext = "zip"
	}
	archiveName := fmt.Sprintf("routeweaver-%s-%s-%s.%s", tag, goos, goarch, ext)
	archiveURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", repo, tag, archiveName)
	checksumURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/SHA256SUMS", repo, tag)
	sum := sha256.Sum256(archive)
	digest := hex.EncodeToString(sum[:])
	if checksumOverride != "" {
		digest = checksumOverride
	}
	checksumData := []byte(fmt.Sprintf("%s  %s\n", digest, archiveName))
	if checksums != nil {
		checksumData = checksums
	}
	assets := []Asset{
		{Name: archiveName, Size: int64(len(archive)), BrowserDownloadURL: archiveURL},
		{Name: "SHA256SUMS", Size: int64(len(checksumData)), BrowserDownloadURL: checksumURL},
	}
	release, err := json.Marshal(Release{TagName: tag, Assets: assets})
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body []byte
		switch r.URL.String() {
		case "https://api.github.com/repos/acme/RouteWeaver/releases/latest":
			body = release
		case archiveURL:
			body = archive
		case checksumURL:
			body = checksumData
		default:
			return nil, fmt.Errorf("unexpected request URL %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: r}, nil
	})}
}
func installWindowsTestClient(t *testing.T, tag string, archive []byte) *http.Client {
	t.Helper()
	repo := "acme/RouteWeaver"
	archiveName := fmt.Sprintf("routeweaver-%s-windows-amd64.zip", tag)
	archiveURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", repo, tag, archiveName)
	checksumURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/SHA256SUMS", repo, tag)
	sum := sha256.Sum256(archive)
	checksumData := []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), archiveName))
	assets := []Asset{
		{Name: archiveName, Size: int64(len(archive)), BrowserDownloadURL: archiveURL},
		{Name: "SHA256SUMS", Size: int64(len(checksumData)), BrowserDownloadURL: checksumURL},
	}
	release, err := json.Marshal(Release{TagName: tag, Assets: assets})
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body []byte
		switch r.URL.String() {
		case "https://api.github.com/repos/acme/RouteWeaver/releases/latest":
			body = release
		case archiveURL:
			body = archive
		case checksumURL:
			body = checksumData
		default:
			return nil, fmt.Errorf("unexpected request URL %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: r}, nil
	})}
}
func makeWindowsCLIArchive(t *testing.T, version, arch, entryName string, mode os.FileMode, binary []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	header := &zip.FileHeader{Name: entryName}
	header.SetMode(mode)
	file, err := writer.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(binary); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func makeWindowsReleaseArchive(t *testing.T, version, arch string, cli, helper []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, data := range map[string][]byte{
		fmt.Sprintf("routeweaver-%s-windows-%s/routeweaver.exe", version, arch):               cli,
		fmt.Sprintf("routeweaver-%s-windows-%s/routeweaver-update-helper.exe", version, arch): helper,
	} {
		header := &zip.FileHeader{Name: name}
		header.SetMode(0o755)
		entry, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestExtractWindowsBinaryAcceptsExpectedExecutable(t *testing.T) {
	want := []byte("windows-routeweaver-binary")
	archive := makeWindowsCLIArchive(t, "v1.2.0", "amd64", "routeweaver-v1.2.0-windows-amd64/routeweaver.exe", 0o755, want)
	got, err := extractWindowsBinary(archive, "v1.2.0", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("extracted binary = %q, want %q", got, want)
	}
}

func TestExtractWindowsBinaryRejectsTraversalAndSymlinks(t *testing.T) {
	traversal := makeWindowsCLIArchive(t, "v1.2.0", "amd64", "../routeweaver.exe", 0o755, []byte("bad"))
	if _, err := extractWindowsBinary(traversal, "v1.2.0", "amd64"); err == nil {
		t.Fatal("expected traversal path rejection")
	}
	symlink := makeWindowsCLIArchive(t, "v1.2.0", "amd64", "routeweaver-v1.2.0-windows-amd64/routeweaver.exe", os.ModeSymlink|0o777, []byte("target"))
	if _, err := extractWindowsBinary(symlink, "v1.2.0", "amd64"); err == nil {
		t.Fatal("expected symlink entry rejection")
	}
}

func TestExtractWindowsBinariesRequiresBothReleaseExecutables(t *testing.T) {
	cli := []byte("windows-cli")
	helper := []byte("windows-helper")
	archive := makeWindowsReleaseArchive(t, "v1.2.0", "amd64", cli, helper)
	got, err := extractWindowsBinaries(archive, "v1.2.0", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.cli, cli) || !bytes.Equal(got.helper, helper) {
		t.Fatalf("unexpected extracted pair: cli=%q helper=%q", got.cli, got.helper)
	}
}

func TestExtractWindowsBinariesRejectsMissingHelper(t *testing.T) {
	archive := makeWindowsCLIArchive(t, "v1.2.0", "amd64", "routeweaver-v1.2.0-windows-amd64/routeweaver.exe", 0o755, []byte("cli"))
	if _, err := extractWindowsBinaries(archive, "v1.2.0", "amd64"); err == nil || !strings.Contains(err.Error(), "helper") {
		t.Fatalf("expected missing helper rejection, got %v", err)
	}
}

func TestExtractWindowsBinariesRejectsDuplicateHelper(t *testing.T) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	entries := []struct {
		name string
		data []byte
	}{
		{"routeweaver-v1.2.0-windows-amd64/routeweaver.exe", []byte("cli")},
		{"routeweaver-v1.2.0-windows-amd64/routeweaver-update-helper.exe", []byte("helper-one")},
		{"routeweaver-v1.2.0-windows-amd64/routeweaver-update-helper.exe", []byte("helper-two")},
	}
	for _, item := range entries {
		entry, err := writer.Create(item.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(item.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := extractWindowsBinaries(buffer.Bytes(), "v1.2.0", "amd64"); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate helper rejection, got %v", err)
	}
}

func TestExtractWindowsBinariesRejectsDuplicateCLI(t *testing.T) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	entries := []struct {
		name string
		data []byte
	}{
		{"routeweaver-v1.2.0-windows-amd64/routeweaver.exe", []byte("cli-one")},
		{"routeweaver-v1.2.0-windows-amd64/routeweaver.exe", []byte("cli-two")},
		{"routeweaver-v1.2.0-windows-amd64/routeweaver-update-helper.exe", []byte("helper")},
	}
	for _, item := range entries {
		entry, err := writer.Create(item.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(item.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := extractWindowsBinaries(buffer.Bytes(), "v1.2.0", "amd64"); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate CLI rejection, got %v", err)
	}
}

func TestChecksumForAssetRejectsMissingAndDuplicateEntries(t *testing.T) {
	valid := strings.Repeat("a", 64)
	if _, err := checksumForAsset([]byte(valid+"  other.tar.gz\\n"), "routeweaver.tar.gz"); err == nil {
		t.Fatal("expected missing asset checksum to be rejected")
	}
	duplicate := []byte(valid + "  routeweaver.tar.gz\\n" + valid + "  routeweaver.tar.gz\\n")
	if _, err := checksumForAsset(duplicate, "routeweaver.tar.gz"); err == nil {
		t.Fatal("expected duplicate asset checksums to be rejected")
	}
}

func TestExtractUnixBinaryRejectsSymlinkEntries(t *testing.T) {
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "routeweaver-v1.2.0-linux-amd64/routeweaver", Typeflag: tar.TypeSymlink, Linkname: "../../outside"}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := extractUnixBinary(compressed.Bytes(), "v1.2.0", "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "unsupported link") {
		t.Fatalf("expected symlink rejection, got %v", err)
	}
}

func TestReplaceExecutableRejectsSymlinkTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real-binary")
	if err := os.WriteFile(target, []byte("trusted"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "routeweaver")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := replaceExecutable(link, []byte("replacement")); err == nil {
		t.Fatal("expected symlink executable path to be rejected")
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "trusted" {
		t.Fatalf("symlink target was modified: %q", got)
	}
}

func TestBuiltCLIBinaryCanBeUpdatedAndRolledBackByCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows executable replacement is covered by helper-process E2E")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	executable := filepath.Join(dir, "routeweaver")
	build := func(version string, output string) {
		t.Helper()
		cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-X main.version="+version, "-o", output, "./cmd/routeweaver")
		cmd.Dir = repoRoot
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build CLI %s: %v\n%s", version, err, data)
		}
	}
	build("v1.1.0", executable)
	newBinaryPath := filepath.Join(dir, "routeweaver-new")
	build("v1.2.0", newBinaryPath)
	newBinary, err := os.ReadFile(newBinaryPath)
	if err != nil {
		t.Fatal(err)
	}
	archive := makeCLIArchive(t, "v1.2.0", runtime.GOOS, runtime.GOARCH, "routeweaver", newBinary)
	client := installTestClientForPlatform(t, "v1.2.0", runtime.GOOS, runtime.GOARCH, archive, nil, "")
	if err := installWithTestProvenance(context.Background(), "acme/RouteWeaver", "v1.1.0", executable, runtime.GOOS, runtime.GOARCH, client); err != nil {
		t.Fatalf("install new CLI binary: %v", err)
	}
	versionOutput, err := exec.Command(executable, "version").CombinedOutput()
	if err != nil {
		t.Fatalf("run updated CLI: %v\n%s", err, versionOutput)
	}
	if strings.TrimSpace(string(versionOutput)) != "RouteWeaver v1.2.0" {
		t.Fatalf("updated CLI reported %q", versionOutput)
	}
	rollbackOutput, err := exec.Command(executable, "rollback-self-update").CombinedOutput()
	if err != nil {
		t.Fatalf("run CLI rollback command: %v\n%s", err, rollbackOutput)
	}
	if !strings.Contains(string(rollbackOutput), "Previous RouteWeaver binary restored") {
		t.Fatalf("unexpected rollback output: %s", rollbackOutput)
	}
	versionOutput, err = exec.Command(executable, "version").CombinedOutput()
	if err != nil {
		t.Fatalf("run rolled-back CLI: %v\n%s", err, versionOutput)
	}
	if strings.TrimSpace(string(versionOutput)) != "RouteWeaver v1.1.0" {
		t.Fatalf("rolled-back CLI reported %q", versionOutput)
	}
	if _, err := os.Lstat(executable + ".previous"); !os.IsNotExist(err) {
		t.Fatalf("CLI rollback did not consume backup: %v", err)
	}
}
func TestInstallFailsClosedWhenGitHubProvenanceIsMissing(t *testing.T) {
	const tag = "v1.2.0"
	oldBinary := []byte("trusted-current-binary")
	executable := filepath.Join(t.TempDir(), "routeweaver")
	if err := os.WriteFile(executable, oldBinary, 0o755); err != nil {
		t.Fatal(err)
	}
	archive := []byte("synthetic archive bytes")
	archiveName := fmt.Sprintf("routeweaver-%s-%s-%s.tar.gz", tag, runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		archiveName = fmt.Sprintf("routeweaver-%s-windows-%s.zip", tag, runtime.GOARCH)
	}
	archiveURL := fmt.Sprintf("https://github.com/acme/RouteWeaver/releases/download/%s/%s", tag, archiveName)
	checksumURL := fmt.Sprintf("https://github.com/acme/RouteWeaver/releases/download/%s/SHA256SUMS", tag)
	digest := sha256.Sum256(archive)
	digestHex := hex.EncodeToString(digest[:])
	checksums := []byte(fmt.Sprintf("%s  %s\n", digestHex, archiveName))
	releaseBytes, err := json.Marshal(Release{TagName: tag, Assets: []Asset{
		{Name: archiveName, Size: int64(len(archive)), BrowserDownloadURL: archiveURL},
		{Name: "SHA256SUMS", Size: int64(len(checksums)), BrowserDownloadURL: checksumURL},
	}})
	if err != nil {
		t.Fatal(err)
	}
	repositoryBytes, _ := json.Marshal(githubRepositoryIdentity{
		ID:       42,
		FullName: "acme/RouteWeaver",
		Visibility: "public",
		Owner: struct {
			ID    int64  `json:"id"`
			Login string `json:"login"`
		}{ID: 7, Login: "acme"},
	})
	commitBytes, _ := json.Marshal(githubCommitResponse{SHA: "0123456789abcdef0123456789abcdef01234567"})
	attestationsBytes := []byte(`{"attestations":[]}`)
	attestationURL := apiBase + "/repos/acme/RouteWeaver/attestations/sha256:" + digestHex + "?predicate_type=provenance&per_page=20"
	client := &http.Client{Transport: provenanceTestRoundTripper(func(request *http.Request) (*http.Response, error) {
		var body []byte
		switch request.URL.String() {
		case apiBase + "/repos/acme/RouteWeaver/releases/latest":
			body = releaseBytes
		case archiveURL:
			body = archive
		case checksumURL:
			body = checksums
		case apiBase + "/repos/acme/RouteWeaver":
			body = repositoryBytes
		case apiBase + "/repos/acme/RouteWeaver/commits/" + tag:
			body = commitBytes
		case attestationURL:
			body = attestationsBytes
		default:
			return nil, fmt.Errorf("unexpected request URL %s", request.URL)
		}
		return &http.Response{
			StatusCode:    http.StatusOK,
			Status:        "200 OK",
			Header:        make(http.Header),
			Body:          io.NopCloser(bytes.NewReader(body)),
			ContentLength: int64(len(body)),
			Request:       request,
		}, nil
	})}

	err = Install(context.Background(), "acme/RouteWeaver", "v1.1.0", executable, runtime.GOOS, runtime.GOARCH, client)
	if err == nil || !strings.Contains(err.Error(), "no provenance attestations") {
		t.Fatalf("expected missing GitHub provenance to fail closed, got %v", err)
	}
	got, readErr := os.ReadFile(executable)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !bytes.Equal(got, oldBinary) {
		t.Fatalf("executable changed after missing provenance: %q", got)
	}
	if _, statErr := os.Lstat(executable + ".previous"); !os.IsNotExist(statErr) {
		t.Fatalf("missing provenance created an executable backup: %v", statErr)
	}
}

func TestInstallVerifiesArchiveAndKeepsPreviousBinaryForRollback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("atomic executable replacement is tested on Unix")
	}
	const tag = "v1.2.0"
	oldBinary := []byte("old-routeweaver-binary")
	newBinary := []byte("new-routeweaver-binary")
	executable := filepath.Join(t.TempDir(), "routeweaver")
	if err := os.WriteFile(executable, oldBinary, 0o755); err != nil {
		t.Fatal(err)
	}
	archive := makeCLIArchive(t, tag, "linux", "amd64", "routeweaver", newBinary)
	client := installTestClient(t, tag, archive, nil, "")
	if err := installWithTestProvenance(context.Background(), "acme/RouteWeaver", "1.1.0", executable, "linux", "amd64", client); err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	got, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, newBinary) {
		t.Fatalf("installed binary = %q, want %q", got, newBinary)
	}
	backup, err := os.ReadFile(executable + ".previous")
	if err != nil {
		t.Fatalf("previous binary backup missing: %v", err)
	}
	if !bytes.Equal(backup, oldBinary) {
		t.Fatalf("backup = %q, want %q", backup, oldBinary)
	}
	if err := Rollback(executable); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	restored, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restored, oldBinary) {
		t.Fatalf("rollback binary = %q, want %q", restored, oldBinary)
	}
	if _, err := os.Lstat(executable + ".previous"); !os.IsNotExist(err) {
		t.Fatalf("rollback should consume backup, got %v", err)
	}
}

func TestInstallChecksumMismatchLeavesExecutableUntouched(t *testing.T) {
	oldBinary := []byte("trusted-current-binary")
	executable := filepath.Join(t.TempDir(), "routeweaver")
	if err := os.WriteFile(executable, oldBinary, 0o755); err != nil {
		t.Fatal(err)
	}
	archive := makeCLIArchive(t, "v1.2.0", "linux", "amd64", "routeweaver", []byte("untrusted-new-binary"))
	client := installTestClient(t, "v1.2.0", archive, nil, strings.Repeat("0", 64))
	err := installWithTestProvenance(context.Background(), "acme/RouteWeaver", "1.1.0", executable, "linux", "amd64", client)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("expected checksum error, got %v", err)
	}
	got, readErr := os.ReadFile(executable)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !bytes.Equal(got, oldBinary) {
		t.Fatalf("executable changed after checksum failure: %q", got)
	}
	if _, statErr := os.Lstat(executable + ".previous"); !os.IsNotExist(statErr) {
		t.Fatalf("backup must not be created before verification: %v", statErr)
	}
}

func TestInstallRejectsExistingBackupInsteadOfOverwritingIt(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "routeweaver")
	if err := os.WriteFile(executable, []byte("current"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executable+".previous", []byte("older-backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := makeCLIArchive(t, "v1.2.0", "linux", "amd64", "routeweaver", []byte("new"))
	err := installWithTestProvenance(context.Background(), "acme/RouteWeaver", "1.1.0", executable, "linux", "amd64", installTestClient(t, "v1.2.0", archive, nil, ""))
	if err == nil || !strings.Contains(err.Error(), "backup") {
		t.Fatalf("expected existing backup refusal, got %v", err)
	}
	got, _ := os.ReadFile(executable + ".previous")
	if string(got) != "older-backup" {
		t.Fatalf("existing backup was overwritten: %q", got)
	}
}

func TestInstallWindowsVerifiesZIPBeforeHelperHandoff(t *testing.T) {
	const tag = "v1.2.0"
	executable := filepath.Join(t.TempDir(), "routeweaver.exe")
	oldBinary := []byte("windows-binary")
	if err := os.WriteFile(executable, oldBinary, 0o755); err != nil {
		t.Fatal(err)
	}
	archive := makeWindowsReleaseArchive(t, tag, "amd64", []byte("new-windows-binary"), []byte("new-windows-helper"))
	err := installWithTestProvenance(context.Background(), "acme/RouteWeaver", "1.1.0", executable, "windows", "amd64", installWindowsTestClient(t, tag, archive))
	if err == nil {
		t.Fatal("expected helper handoff to be unavailable in this test process")
	}
	if runtime.GOOS == "windows" {
		if !strings.Contains(err.Error(), "helper") {
			t.Fatalf("expected Windows helper validation error after ZIP verification, got %v", err)
		}
	} else if !strings.Contains(err.Error(), "helper is unavailable") {
		t.Fatalf("expected platform stub error after ZIP verification, got %v", err)
	}
	got, readErr := os.ReadFile(executable)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !bytes.Equal(got, oldBinary) {
		t.Fatalf("failed Windows handoff modified executable: %q", got)
	}
}

func TestInstallRejectsArchivePathTraversal(t *testing.T) {
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	tw := tar.NewWriter(gz)
	payload := []byte("malicious")
	if err := tw.WriteHeader(&tar.Header{Name: "../routeweaver", Mode: 0o755, Size: int64(len(payload)), Typeflag: tar.TypeReg}); err != nil {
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
	executable := filepath.Join(t.TempDir(), "routeweaver")
	if err := os.WriteFile(executable, []byte("current"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := installWithTestProvenance(context.Background(), "acme/RouteWeaver", "1.1.0", executable, "linux", "amd64", installTestClient(t, "v1.2.0", compressed.Bytes(), nil, ""))
	if err == nil {
		t.Fatal("expected archive traversal rejection")
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(executable), "routeweaver")); err != nil {
		t.Fatalf("current executable disappeared: %v", err)
	}
}

func TestDownloadReleaseAssetRejectsNonSuccessStatus(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusForbidden,
			Status:     "403 Forbidden",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("denied")),
			Request:    r,
		}, nil
	})}
	if _, err := downloadReleaseAsset(context.Background(), client, "https://github.com/acme/asset", 16); err == nil || !strings.Contains(err.Error(), "403 Forbidden") {
		t.Fatalf("expected non-success response to be rejected, got %v", err)
	}
}

func TestDownloadReleaseAssetRejectsOversizedBodyWithoutContentLength(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    http.StatusOK,
			Status:        "200 OK",
			Header:        make(http.Header),
			Body:          io.NopCloser(strings.NewReader("12345")),
			ContentLength: -1,
			Request:       r,
		}, nil
	})}
	if _, err := downloadReleaseAsset(context.Background(), client, "https://github.com/acme/asset", 4); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("expected oversized body to be rejected, got %v", err)
	}
}

func TestDownloadReleaseAssetRejectsContentLengthMismatch(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    http.StatusOK,
			Status:        "200 OK",
			Header:        make(http.Header),
			Body:          io.NopCloser(strings.NewReader("short")),
			ContentLength: 10,
			Request:       r,
		}, nil
	})}
	if _, err := downloadReleaseAsset(context.Background(), client, "https://github.com/acme/asset", 16); err == nil || !strings.Contains(err.Error(), "content length mismatch") {
		t.Fatalf("expected content length mismatch to be rejected, got %v", err)
	}
}

func TestChecksumForAssetRejectsMalformedAndInvalidDigests(t *testing.T) {
	for name, data := range map[string][]byte{
		"malformed line": []byte("not-a-checksum-line\n"),
		"short digest":   []byte("abcd  routeweaver.tar.gz\n"),
		"non-hex digest": []byte(strings.Repeat("z", 64) + "  routeweaver.tar.gz\n"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := checksumForAsset(data, "routeweaver.tar.gz"); err == nil {
				t.Fatal("expected invalid checksum manifest to be rejected")
			}
		})
	}
}

func TestRollbackRejectsSymlinkBackupWithoutChangingExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions vary on Windows")
	}
	dir := t.TempDir()
	executable := filepath.Join(dir, "routeweaver")
	target := filepath.Join(dir, "trusted-backup")
	if err := os.WriteFile(executable, []byte("current-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("outside-binary"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, executable+".previous"); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := Rollback(executable); err == nil || !strings.Contains(err.Error(), "non-symlink") {
		t.Fatalf("expected symlink backup to be rejected, got %v", err)
	}
	got, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "current-binary" {
		t.Fatalf("executable changed after rejected rollback: %q", got)
	}
}

func installWithTestProvenance(ctx context.Context, repository, currentVersion, executablePath, goos, goarch string, client *http.Client) error {
	return InstallWithVerifier(ctx, repository, currentVersion, executablePath, goos, goarch, client,
		func(context.Context, *http.Client, string, string, string, []byte) error { return nil })
}

func TestExtractWindowsBinariesAllowsOnlyReleaseMetadata(t *testing.T) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	entries := []struct {
		name string
		data []byte
	}{
		{"routeweaver-v1.2.0-windows-amd64/routeweaver.exe", []byte("cli")},
		{"routeweaver-v1.2.0-windows-amd64/routeweaver-update-helper.exe", []byte("helper")},
		{"routeweaver-v1.2.0-windows-amd64/README.md", []byte("readme")},
		{"routeweaver-v1.2.0-windows-amd64/LICENSE", []byte("license")},
		{"routeweaver-v1.2.0-windows-amd64/NOTICE", []byte("notice")},
		{"routeweaver-v1.2.0-windows-amd64/docs/release-install.md", []byte("documentation")},
		{"routeweaver-v1.2.0-windows-amd64/config/policy.example.yaml", []byte("policy")},
	}
	for _, item := range entries {
		entry, err := writer.Create(item.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(item.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := extractWindowsBinaries(buffer.Bytes(), "v1.2.0", "amd64"); err != nil {
		t.Fatalf("expected documented release metadata to be allowed, got %v", err)
	}
}

func TestExtractWindowsBinariesRejectsDuplicateReleaseMetadata(t *testing.T) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	entries := []struct {
		name string
		data []byte
	}{
		{"routeweaver-v1.2.0-windows-amd64/routeweaver.exe", []byte("cli")},
		{"routeweaver-v1.2.0-windows-amd64/routeweaver-update-helper.exe", []byte("helper")},
		{"routeweaver-v1.2.0-windows-amd64/README.md", []byte("readme-one")},
		{"routeweaver-v1.2.0-windows-amd64/README.md", []byte("readme-two")},
	}
	for _, item := range entries {
		entry, err := writer.Create(item.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(item.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := extractWindowsBinaries(buffer.Bytes(), "v1.2.0", "amd64"); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate metadata rejection, got %v", err)
	}
}
