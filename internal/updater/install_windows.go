//go:build windows

package updater

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/ZelleoO/RouteWeaver/internal/updaterhelper"
)

func installWindowsExecutable(ctx context.Context, repository, currentVersion, executablePath, goarch string, client *http.Client) error {
	if client == nil { client = newHTTPClient() }
	release, err := check(ctx, repository, currentVersion, "windows", goarch, client)
	if err != nil { return err }
	if !release.UpdateAvailable { return ErrAlreadyLatest }
	archive, err := downloadReleaseAsset(ctx, client, release.AssetURL, release.AssetSize)
	if err != nil { return fmt.Errorf("download Windows release archive: %w", err) }
	if int64(len(archive)) != release.AssetSize { return fmt.Errorf("Windows archive size does not match GitHub release metadata") }
	checksums, err := downloadReleaseAsset(ctx, client, release.ChecksumsURL, release.ChecksumsSize)
	if err != nil { return fmt.Errorf("download release checksums: %w", err) }
	if int64(len(checksums)) != release.ChecksumsSize { return fmt.Errorf("SHA256SUMS size does not match GitHub release metadata") }
	expected, err := checksumForAsset(checksums, release.AssetName)
	if err != nil { return err }
	actual := sha256.Sum256(archive)
	if !strings.EqualFold(hex.EncodeToString(actual[:]), expected) { return fmt.Errorf("Windows release archive SHA256 checksum mismatch") }
	binary, err := extractWindowsBinary(archive, release.LatestVersion, goarch)
	if err != nil { return fmt.Errorf("extract verified Windows RouteWeaver binary: %w", err) }

	target, err := filepath.Abs(executablePath)
	if err != nil { return fmt.Errorf("resolve current executable: %w", err) }
	if filepath.Base(target) != "routeweaver.exe" { return fmt.Errorf("Windows self-update requires the executable to be named routeweaver.exe") }
	dir := filepath.Dir(target)
	dirInfo, err := os.Lstat(dir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 { return fmt.Errorf("executable parent must be a real directory") }
	targetInfo, err := os.Lstat(target)
	if err != nil || !targetInfo.Mode().IsRegular() || targetInfo.Mode()&os.ModeSymlink != 0 { return fmt.Errorf("current executable must be a regular non-symlink file") }
	helper := filepath.Join(dir, "routeweaver-update-helper.exe")
	helperInfo, err := os.Lstat(helper)
	if err != nil || !helperInfo.Mode().IsRegular() || helperInfo.Mode()&os.ModeSymlink != 0 { return fmt.Errorf("Windows update helper is missing or unsafe: %s", helper) }
	backup := target + ".previous"
	if _, err := os.Lstat(backup); err == nil { return fmt.Errorf("previous-version backup already exists at %s; rollback or move it before updating again", backup) } else if !os.IsNotExist(err) { return fmt.Errorf("inspect previous-version backup: %w", err) }
	stage, err := os.CreateTemp(dir, ".routeweaver-update-*.exe")
	if err != nil { return fmt.Errorf("create staged executable: %w", err) }
	stagePath := stage.Name()
	handedOff := false
	defer func() { if !handedOff { _ = os.Remove(stagePath) } }()
	if err := stage.Chmod(targetInfo.Mode().Perm()); err != nil { stage.Close(); return fmt.Errorf("set staged executable permissions: %w", err) }
	if _, err := stage.Write(binary); err != nil { stage.Close(); return fmt.Errorf("write staged executable: %w", err) }
	if err := stage.Sync(); err != nil { stage.Close(); return fmt.Errorf("sync staged executable: %w", err) }
	if err := stage.Close(); err != nil { return fmt.Errorf("close staged executable: %w", err) }
	if err := updaterhelper.Start(helper, target, stagePath, backup, os.Getpid()); err != nil { return err }
	handedOff = true
	return nil
}


func rollbackWindowsExecutable(executablePath string) error {
	target, err := filepath.Abs(executablePath)
	if err != nil { return fmt.Errorf("resolve current executable: %w", err) }
	if filepath.Base(target) != "routeweaver.exe" { return fmt.Errorf("Windows rollback requires the executable to be named routeweaver.exe") }
	dir := filepath.Dir(target)
	helper := filepath.Join(dir, "routeweaver-update-helper.exe")
	if info, err := os.Lstat(helper); err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("Windows update helper is missing or unsafe: %s", helper)
	}
	if err := updaterhelper.StartRollback(helper, target, target+".previous", os.Getpid()); err != nil { return err }
	return nil
}
