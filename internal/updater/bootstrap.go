package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Bootstrap downloads the latest stable Linux archive, verifies its checksum
// and GitHub build provenance, then creates a new executable without replacing
// an existing file. It is intended for first installation, not self-update.
func Bootstrap(ctx context.Context, repository, destination, goos, goarch string, client *http.Client) (string, error) {
	return BootstrapWithVerifier(ctx, repository, destination, goos, goarch, client, verifyReleaseProvenance)
}

// BootstrapWithVerifier exposes a deterministic verifier seam for tests.
// Production callers must use Bootstrap, which always verifies GitHub provenance.
func BootstrapWithVerifier(ctx context.Context, repository, destination, goos, goarch string, client *http.Client, verifier ProvenanceVerifier) (string, error) {
	if verifier == nil {
		return "", fmt.Errorf("release provenance verifier is required")
	}
	if goos != "linux" {
		return "", fmt.Errorf("first-install bootstrap currently supports Linux only")
	}
	if goarch != "amd64" && goarch != "arm64" {
		return "", fmt.Errorf("first-install bootstrap supports Linux amd64 and arm64 only")
	}
	if strings.TrimSpace(destination) == "" || !filepath.IsAbs(destination) {
		return "", fmt.Errorf("bootstrap destination must be an absolute path")
	}
	if client == nil {
		client = newHTTPClient()
	}
	release, err := check(ctx, repository, "0.0.0", goos, goarch, client)
	if err != nil {
		return "", fmt.Errorf("resolve trusted stable release: %w", err)
	}
	archive, err := downloadReleaseAsset(ctx, client, release.AssetURL, release.AssetSize)
	if err != nil {
		return "", fmt.Errorf("download release archive: %w", err)
	}
	if int64(len(archive)) != release.AssetSize {
		return "", fmt.Errorf("release archive size does not match GitHub metadata")
	}
	checksums, err := downloadReleaseAsset(ctx, client, release.ChecksumsURL, release.ChecksumsSize)
	if err != nil {
		return "", fmt.Errorf("download release checksums: %w", err)
	}
	if int64(len(checksums)) != release.ChecksumsSize {
		return "", fmt.Errorf("checksum manifest size does not match GitHub metadata")
	}
	expected, err := checksumForAsset(checksums, release.AssetName)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(archive)
	if !strings.EqualFold(hex.EncodeToString(digest[:]), expected) {
		return "", fmt.Errorf("release archive SHA-256 checksum mismatch")
	}
	if err := verifier(ctx, client, repository, release.LatestVersion, release.AssetName, digest[:]); err != nil {
		return "", fmt.Errorf("release provenance verification failed; no executable was installed: %w", err)
	}
	binary, err := extractUnixBinary(archive, release.LatestVersion, goos, goarch)
	if err != nil {
		return "", fmt.Errorf("extract verified RouteWeaver binary: %w", err)
	}
	if err := installNewExecutable(destination, binary); err != nil {
		return "", err
	}
	return release.LatestVersion, nil
}

func installNewExecutable(destination string, binary []byte) error {
	if len(binary) == 0 || len(binary) > maxExtractedBinarySize {
		return fmt.Errorf("verified executable has an invalid or excessive size")
	}
	absolute, err := filepath.Abs(destination)
	if err != nil {
		return fmt.Errorf("resolve bootstrap destination: %w", err)
	}
	parent := filepath.Dir(absolute)
	if err := requireRealDirectoryChain(parent); err != nil {
		return err
	}
	if _, err := os.Lstat(absolute); err == nil {
		return fmt.Errorf("bootstrap destination already exists; refusing to overwrite %s", absolute)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect bootstrap destination: %w", err)
	}

	stage, err := os.CreateTemp(parent, ".routeweaver-bootstrap-*")
	if err != nil {
		return fmt.Errorf("create staged executable: %w", err)
	}
	stagePath := stage.Name()
	defer os.Remove(stagePath)
	if err := stage.Chmod(0o755); err != nil {
		_ = stage.Close()
		return fmt.Errorf("set executable permissions: %w", err)
	}
	if _, err := stage.Write(binary); err != nil {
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
	// A hard link is an atomic no-replace publication on the same filesystem.
	// Unlike Rename, it cannot overwrite a file created concurrently.
	if err := os.Link(stagePath, absolute); err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("bootstrap destination appeared concurrently; refusing to overwrite %s", absolute)
		}
		return fmt.Errorf("publish verified executable without overwrite: %w", err)
	}
	if err := syncDirectory(parent); err != nil {
		_ = os.Remove(absolute)
		return fmt.Errorf("sync bootstrap destination directory: %w", err)
	}
	return nil
}

func requireRealDirectoryChain(directory string) error {
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return fmt.Errorf("resolve destination directory: %w", err)
	}
	volume := filepath.VolumeName(absolute)
	rest := strings.TrimPrefix(absolute, volume)
	current := volume + string(filepath.Separator)
	for _, component := range strings.Split(strings.Trim(rest, string(filepath.Separator)), string(filepath.Separator)) {
		if component == "" {
			continue
		}
		current = filepath.Join(current, component)
		info, err := os.Lstat(current)
		if err != nil {
			return fmt.Errorf("inspect destination directory %s: %w", current, err)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("bootstrap destination path contains a non-directory or symlink: %s", current)
		}
	}
	return nil
}

// Keep the runtime guard explicit if this helper is reused by another caller.
var _ = runtime.GOOS
