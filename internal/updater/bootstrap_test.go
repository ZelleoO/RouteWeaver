//go:build !windows

// These filesystem durability tests cover the Linux/macOS bootstrap path.
// The production bootstrap rejects Windows; Windows does not support syncing
// an opened directory through os.File.Sync in the same way as Unix filesystems.
package updater

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallNewExecutableCreatesPrivateNewTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "bin", "routeweaver")
	if err := os.Mkdir(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := installNewExecutable(target, []byte("verified-binary")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o755 {
		t.Fatalf("unexpected installed file mode: %v", info.Mode())
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "verified-binary" {
		t.Fatalf("installed bytes = %q, err=%v", data, err)
	}
}

func TestInstallNewExecutableNeverOverwritesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "routeweaver")
	if err := os.WriteFile(target, []byte("existing"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := installNewExecutable(target, []byte("replacement"))
	if err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("expected no-overwrite error, got %v", err)
	}
	data, readErr := os.ReadFile(target)
	if readErr != nil || string(data) != "existing" {
		t.Fatalf("existing target changed: %q, err=%v", data, readErr)
	}
}

func TestInstallNewExecutableRejectsSymlinkDirectory(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(root, "linked")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	target := filepath.Join(linkDir, "routeweaver")
	if err := installNewExecutable(target, []byte("verified-binary")); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink path rejection, got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(realDir, "routeweaver")); !os.IsNotExist(err) {
		t.Fatalf("symlink target was unexpectedly created: %v", err)
	}
}

func TestInstallNewExecutableRejectsEmptyBinary(t *testing.T) {
	err := installNewExecutable(filepath.Join(t.TempDir(), "routeweaver"), nil)
	if err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("expected invalid binary error, got %v", err)
	}
}
