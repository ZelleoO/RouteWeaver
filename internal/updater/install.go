package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"runtime"
	"strings"
)

const maxExtractedBinarySize = 128 << 20

var ErrAlreadyLatest = errors.New("RouteWeaver is already up to date")

var ErrUpdateScheduled = errors.New("Windows paired CLI/helper transaction was scheduled; the staged helper will replace both executables after this process exits")

// Install downloads and verifies the platform archive. Windows replacement is
// delegated to a separate helper process because the running .exe cannot replace itself.
func Install(ctx context.Context, repository, currentVersion, executablePath, goos, goarch string, client *http.Client) error {
	return InstallWithVerifier(ctx, repository, currentVersion, executablePath, goos, goarch, client, verifyReleaseProvenance)
}

// InstallRelease installs one explicitly selected published prerelease. It is
// intended for release acceptance and opt-in preview workflows; normal
// self-update continues to select only the latest stable release.
func InstallRelease(ctx context.Context, repository, releaseTag, currentVersion, executablePath, goos, goarch string, client *http.Client) error {
	return installWithCheck(ctx, repository, currentVersion, executablePath, goos, goarch, client,
		func(ctx context.Context, repository, currentVersion, goos, goarch string, client *http.Client) (Result, error) {
			return checkTag(ctx, repository, releaseTag, currentVersion, goos, goarch, client)
		}, verifyReleaseProvenance)
}

// InstallWithVerifier is the deterministic integration seam used by updater
// lifecycle tests. Production callers use Install for the stable channel or
// InstallRelease for an explicitly selected prerelease; both verify provenance.
func InstallWithVerifier(ctx context.Context, repository, currentVersion, executablePath, goos, goarch string, client *http.Client, verifier ProvenanceVerifier) error {
	return installWithCheck(ctx, repository, currentVersion, executablePath, goos, goarch, client,
		func(ctx context.Context, repository, currentVersion, goos, goarch string, client *http.Client) (Result, error) {
			return check(ctx, repository, currentVersion, goos, goarch, client)
		}, verifier)
}

type releaseChecker func(context.Context, string, string, string, string, *http.Client) (Result, error)

func installWithCheck(ctx context.Context, repository, currentVersion, executablePath, goos, goarch string, client *http.Client, checker releaseChecker, verifier ProvenanceVerifier) error {
	if verifier == nil {
		return fmt.Errorf("release provenance verifier is required")
	}
	if checker == nil {
		return fmt.Errorf("release selector is required")
	}
	if goos != "linux" && goos != "darwin" && goos != "windows" {
		return fmt.Errorf("self-update is supported only on Linux, macOS and Windows; current platform is %s", goos)
	}
	if client == nil {
		client = newHTTPClient()
	}
	release, err := checker(ctx, repository, currentVersion, goos, goarch, client)
	if err != nil {
		return err
	}
	if !release.UpdateAvailable {
		return ErrAlreadyLatest
	}
	archive, err := downloadReleaseAsset(ctx, client, release.AssetURL, release.AssetSize)
	if err != nil {
		return fmt.Errorf("download release archive: %w", err)
	}
	if int64(len(archive)) != release.AssetSize {
		return fmt.Errorf("release archive size does not match GitHub release metadata")
	}
	checksums, err := downloadReleaseAsset(ctx, client, release.ChecksumsURL, release.ChecksumsSize)
	if err != nil {
		return fmt.Errorf("download release checksums: %w", err)
	}
	if int64(len(checksums)) != release.ChecksumsSize {
		return fmt.Errorf("SHA256SUMS size does not match GitHub release metadata")
	}
	expected, err := checksumForAsset(checksums, release.AssetName)
	if err != nil {
		return err
	}
	actual := sha256.Sum256(archive)
	if !strings.EqualFold(hex.EncodeToString(actual[:]), expected) {
		return fmt.Errorf("release archive SHA256 checksum mismatch")
	}
	if err := verifier(ctx, client, repository, release.LatestVersion, release.AssetName, actual[:]); err != nil {
		return fmt.Errorf("release provenance verification failed; installed executable was not changed: %w", err)
	}
	if goos == "windows" {
		// Both staged images are bound to the same provenance-verified archive;
		// never accept a CLI-only Windows payload or update the pair independently.
		binaries, err := extractWindowsBinaries(archive, release.LatestVersion, goarch)
		if err != nil {
			return fmt.Errorf("extract verified Windows release executables: %w", err)
		}
		return scheduleWindowsInstall(executablePath, binaries.cli, binaries.helper)
	}
	binary, err := extractUnixBinary(archive, release.LatestVersion, goos, goarch)
	if err != nil {
		return fmt.Errorf("extract verified RouteWeaver binary: %w", err)
	}
	return replaceExecutable(executablePath, binary)
}

func downloadReleaseAsset(ctx context.Context, client *http.Client, assetURL string, maxSize int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create asset request: %w", err)
	}
	request.Header.Set("User-Agent", "RouteWeaver-Updater/1.0")
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("asset server returned %s", response.Status)
	}
	if response.ContentLength > maxSize {
		return nil, fmt.Errorf("asset exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxSize+1))
	if err != nil {
		return nil, fmt.Errorf("read release asset: %w", err)
	}
	if int64(len(data)) > maxSize {
		return nil, fmt.Errorf("asset exceeds size limit")
	}
	if response.ContentLength >= 0 && int64(len(data)) != response.ContentLength {
		return nil, fmt.Errorf("asset content length mismatch")
	}
	return data, nil
}

func checksumForAsset(data []byte, assetName string) (string, error) {
	var result string
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			if strings.TrimSpace(line) == "" {
				continue
			}
			return "", fmt.Errorf("SHA256SUMS contains a malformed line")
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name != assetName {
			continue
		}
		if result != "" {
			return "", fmt.Errorf("SHA256SUMS contains duplicate entries for %s", assetName)
		}
		if len(fields[0]) != 64 {
			return "", fmt.Errorf("SHA256SUMS contains an invalid digest for %s", assetName)
		}
		if _, err := hex.DecodeString(fields[0]); err != nil {
			return "", fmt.Errorf("SHA256SUMS contains an invalid digest for %s: %w", assetName, err)
		}
		result = strings.ToLower(fields[0])
	}
	if result == "" {
		return "", fmt.Errorf("SHA256SUMS does not contain %s", assetName)
	}
	return result, nil
}

func extractUnixBinary(archive []byte, version, goos, goarch string) ([]byte, error) {
	if goos != "linux" && goos != "darwin" {
		return nil, fmt.Errorf("unsupported archive platform %s", goos)
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("open gzip archive: %w", err)
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	expected := fmt.Sprintf("routeweaver-%s-%s-%s/routeweaver", version, goos, goarch)
	var binary []byte
	entries := 0
	var totalUncompressed int64
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar archive: %w", err)
		}
		entries++
		if entries > 10000 {
			return nil, fmt.Errorf("archive contains too many entries")
		}
		rawName := filepath.ToSlash(header.Name)
		name := strings.TrimSuffix(rawName, "/")
		if rawName != name && header.Typeflag != tar.TypeDir {
			return nil, fmt.Errorf("archive contains an unsafe path %q", header.Name)
		}
		clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(name)))
		if name == "" || strings.HasPrefix(name, "/") || clean == "." || clean == ".." ||
			strings.HasPrefix(clean, "../") || clean != name {
			return nil, fmt.Errorf("archive contains an unsafe path %q", header.Name)
		}
		if header.Size < 0 || header.Size > maxExtractedBinarySize {
			return nil, fmt.Errorf("archive entry %q has an invalid or excessive size", name)
		}
		totalUncompressed += header.Size
		if totalUncompressed > 512<<20 {
			return nil, fmt.Errorf("archive uncompressed size exceeds limit")
		}
		switch header.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg, tar.TypeRegA:
			if name != expected {
				continue
			}
			if binary != nil {
				return nil, fmt.Errorf("archive contains duplicate RouteWeaver binaries")
			}
			data, err := io.ReadAll(io.LimitReader(reader, maxExtractedBinarySize+1))
			if err != nil {
				return nil, fmt.Errorf("read RouteWeaver binary: %w", err)
			}
			if len(data) == 0 || len(data) > maxExtractedBinarySize || int64(len(data)) != header.Size {
				return nil, fmt.Errorf("RouteWeaver binary has an invalid size")
			}
			binary = data
		case tar.TypeSymlink, tar.TypeLink, tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
			return nil, fmt.Errorf("archive contains unsupported link or special file %q", name)
		default:
			return nil, fmt.Errorf("archive contains unsupported entry type for %q", name)
		}
	}
	if binary == nil {
		return nil, fmt.Errorf("archive does not contain expected binary %s", expected)
	}
	return binary, nil
}

type windowsReleaseBinaries struct {
	cli    []byte
	helper []byte
}

// extractWindowsBinary is retained as a narrow compatibility helper for tests
// and callers that only need the CLI member. Production Windows installation
// uses extractWindowsBinaries and requires both members from the same archive.
func extractWindowsBinary(archive []byte, version, goarch string) ([]byte, error) {
	binaries, err := extractWindowsArchiveEntries(archive, version, goarch, false)
	if err != nil {
		return nil, err
	}
	return binaries.cli, nil
}

func extractWindowsBinaries(archive []byte, version, goarch string) (windowsReleaseBinaries, error) {
	return extractWindowsArchiveEntries(archive, version, goarch, true)
}

func extractWindowsArchiveEntries(archive []byte, version, goarch string, requireHelper bool) (windowsReleaseBinaries, error) {
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return windowsReleaseBinaries{}, fmt.Errorf("open ZIP archive: %w", err)
	}
	root := fmt.Sprintf("routeweaver-%s-windows-%s/", version, goarch)
	rootDirectory := strings.TrimSuffix(root, "/")
	expectedCLI := root + "routeweaver.exe"
	expectedHelper := root + "routeweaver-update-helper.exe"
	allowedMetadata := map[string]struct{}{
		root + "README.md": {},
		root + "LICENSE":   {},
		root + "NOTICE":    {},
	}
	seenEntries := make(map[string]struct{}, len(reader.File))
	var binaries windowsReleaseBinaries
	var total uint64
	if len(reader.File) > 10000 {
		return windowsReleaseBinaries{}, fmt.Errorf("archive contains too many entries")
	}
	for _, file := range reader.File {
		raw := file.Name
		if strings.Contains(raw, "\\") || strings.HasPrefix(raw, "/") || strings.Contains(raw, ":") {
			return windowsReleaseBinaries{}, fmt.Errorf("archive contains an unsafe path %q", raw)
		}
		name := strings.TrimSuffix(raw, "/")
		if raw != name && !file.FileInfo().IsDir() {
			return windowsReleaseBinaries{}, fmt.Errorf("archive contains an unsafe path %q", raw)
		}
		clean := pathpkg.Clean(name)
		if name == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean != name {
			return windowsReleaseBinaries{}, fmt.Errorf("archive contains an unsafe path %q", raw)
		}
		if _, duplicate := seenEntries[name]; duplicate {
			return windowsReleaseBinaries{}, fmt.Errorf("archive contains duplicate entry %q", name)
		}
		seenEntries[name] = struct{}{}
		mode := file.Mode()
		if mode&os.ModeSymlink != 0 || (!file.FileInfo().IsDir() && !mode.IsRegular()) {
			return windowsReleaseBinaries{}, fmt.Errorf("archive contains a link or special file %q", name)
		}
		if file.UncompressedSize64 > maxExtractedBinarySize {
			return windowsReleaseBinaries{}, fmt.Errorf("archive entry %q exceeds size limit", name)
		}
		total += file.UncompressedSize64
		if total > 512<<20 {
			return windowsReleaseBinaries{}, fmt.Errorf("archive uncompressed size exceeds limit")
		}
		supportPath := name == root+"docs" || strings.HasPrefix(name, root+"docs/") ||
			name == root+"config" || strings.HasPrefix(name, root+"config/")
		if file.FileInfo().IsDir() {
			if name != rootDirectory && !supportPath {
				return windowsReleaseBinaries{}, fmt.Errorf("archive contains an unexpected directory %q", name)
			}
			continue
		}
		if _, metadata := allowedMetadata[name]; metadata {
			continue
		}
		if supportPath {
			continue
		}
		if name != expectedCLI && name != expectedHelper {
			return windowsReleaseBinaries{}, fmt.Errorf("archive contains an unexpected file %q", name)
		}
		var destination *[]byte
		if name == expectedCLI {
			destination = &binaries.cli
		} else {
			destination = &binaries.helper
		}
		if *destination != nil {
			return windowsReleaseBinaries{}, fmt.Errorf("archive contains duplicate executable %s", name)
		}
		input, err := file.Open()
		if err != nil {
			return windowsReleaseBinaries{}, fmt.Errorf("open %s: %w", name, err)
		}
		data, readErr := io.ReadAll(io.LimitReader(input, maxExtractedBinarySize+1))
		closeErr := input.Close()
		if readErr != nil {
			return windowsReleaseBinaries{}, fmt.Errorf("read %s: %w", name, readErr)
		}
		if closeErr != nil {
			return windowsReleaseBinaries{}, fmt.Errorf("close %s: %w", name, closeErr)
		}
		if len(data) == 0 || len(data) > maxExtractedBinarySize || uint64(len(data)) != file.UncompressedSize64 {
			return windowsReleaseBinaries{}, fmt.Errorf("%s has an invalid size", name)
		}
		*destination = data
	}
	if binaries.cli == nil {
		return windowsReleaseBinaries{}, fmt.Errorf("archive does not contain expected binary %s", expectedCLI)
	}
	if requireHelper && binaries.helper == nil {
		return windowsReleaseBinaries{}, fmt.Errorf("archive does not contain expected helper %s", expectedHelper)
	}
	return binaries, nil
}

func replaceExecutable(executablePath string, replacement []byte) error {
	absolute, err := filepath.Abs(executablePath)
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	parent := filepath.Dir(absolute)
	parentInfo, err := os.Lstat(parent)
	if err != nil {
		return fmt.Errorf("inspect executable directory: %w", err)
	}
	if !parentInfo.IsDir() || parentInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("executable parent must be a real directory")
	}
	currentInfo, err := os.Lstat(absolute)
	if err != nil {
		return fmt.Errorf("inspect current executable: %w", err)
	}
	if !currentInfo.Mode().IsRegular() || currentInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("current executable must be a regular non-symlink file")
	}
	if currentInfo.Size() < 1 || currentInfo.Size() > maxExtractedBinarySize {
		return fmt.Errorf("current executable has an invalid or excessive size")
	}
	if runtime.GOOS != "windows" && currentInfo.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("current executable has no execute permission")
	}
	backupPath := absolute + ".previous"
	if _, err := os.Lstat(backupPath); err == nil {
		return fmt.Errorf("previous-version backup already exists at %s; rollback or move it before updating again", backupPath)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect previous-version backup: %w", err)
	}
	current, err := os.ReadFile(absolute)
	if err != nil {
		return fmt.Errorf("read current executable: %w", err)
	}
	if len(replacement) == 0 || len(replacement) > maxExtractedBinarySize {
		return fmt.Errorf("replacement executable has an invalid or excessive size")
	}
	stage, err := os.CreateTemp(parent, ".routeweaver-update-*")
	if err != nil {
		return fmt.Errorf("create staged executable: %w", err)
	}
	stagePath := stage.Name()
	defer os.Remove(stagePath)
	if err := stage.Chmod(currentInfo.Mode().Perm()); err != nil {
		_ = stage.Close()
		return fmt.Errorf("set staged executable permissions: %w", err)
	}
	if _, err := stage.Write(replacement); err != nil {
		_ = stage.Close()
		return fmt.Errorf("write staged executable: %w", err)
	}
	if err := stage.Sync(); err != nil {
		_ = stage.Close()
		return fmt.Errorf("sync staged executable: %w", err)
	}
	if err := stage.Close(); err != nil {
		return fmt.Errorf("close staged executable: %w", err)
	}
	if err := writeExclusiveFile(backupPath, current, currentInfo.Mode().Perm()); err != nil {
		return fmt.Errorf("create previous-version backup: %w", err)
	}
	if err := os.Rename(stagePath, absolute); err != nil {
		return fmt.Errorf("atomically replace executable: %w", err)
	}
	if err := syncDirectory(parent); err != nil {
		restoreErr := restoreFromBackup(absolute, backupPath, currentInfo.Mode().Perm())
		return fmt.Errorf("sync executable directory after update: %w (restore error: %v)", err, restoreErr)
	}
	return nil
}

// Rollback restores the retained previous executable and consumes the backup
// only after the replacement has been durably written.
func Rollback(executablePath string) error {
	if runtime.GOOS == "windows" {
		return scheduleWindowsRollback(executablePath)
	}
	absolute, err := filepath.Abs(executablePath)
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	info, err := os.Lstat(absolute)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("current executable must be a regular non-symlink file")
	}
	backupPath := absolute + ".previous"
	backupInfo, err := os.Lstat(backupPath)
	if err != nil {
		return fmt.Errorf("inspect previous-version backup: %w", err)
	}
	if !backupInfo.Mode().IsRegular() || backupInfo.Mode()&os.ModeSymlink != 0 ||
		backupInfo.Size() < 1 || backupInfo.Size() > maxExtractedBinarySize {
		return fmt.Errorf("previous-version backup must be a regular non-symlink file of valid size")
	}
	if err := restoreFromBackup(absolute, backupPath, info.Mode().Perm()); err != nil {
		return fmt.Errorf("restore previous executable: %w", err)
	}
	if err := os.Remove(backupPath); err != nil {
		return fmt.Errorf("previous executable restored but backup could not be removed: %w", err)
	}
	return syncDirectory(filepath.Dir(absolute))
}

func restoreFromBackup(executablePath, backupPath string, mode os.FileMode) error {
	backup, err := os.ReadFile(backupPath)
	if err != nil {
		return err
	}
	if len(backup) == 0 || len(backup) > maxExtractedBinarySize {
		return fmt.Errorf("backup has an invalid or excessive size")
	}
	dir := filepath.Dir(executablePath)
	stage, err := os.CreateTemp(dir, ".routeweaver-rollback-*")
	if err != nil {
		return err
	}
	stagePath := stage.Name()
	defer os.Remove(stagePath)
	if err := stage.Chmod(mode); err != nil {
		_ = stage.Close()
		return err
	}
	if _, err := stage.Write(backup); err != nil {
		_ = stage.Close()
		return err
	}
	if err := stage.Sync(); err != nil {
		_ = stage.Close()
		return err
	}
	if err := stage.Close(); err != nil {
		return err
	}
	if err := os.Rename(stagePath, executablePath); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func writeExclusiveFile(path string, data []byte, mode os.FileMode) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return err
	}
	return file.Close()
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
