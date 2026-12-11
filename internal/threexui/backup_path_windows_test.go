//go:build windows

package threexui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteBackupRejectsWindowsJunctionAncestor(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.MkdirAll(filepath.Join(target, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(root, "junction")
	if output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", junction, target).CombinedOutput(); err != nil {
		t.Skipf("cannot create Windows junction: %v: %s", err, output)
	}
	backupPath := filepath.Join(junction, "nested", "backup.json")
	if _, err := writeBackup(backupPath, Backup{}); err == nil || !strings.Contains(err.Error(), "reparse point") {
		t.Fatalf("expected Windows junction rejection, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "nested", "backup.json")); !os.IsNotExist(err) {
		t.Fatalf("backup was created through junction, stat err=%v", err)
	}
}
