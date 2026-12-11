//go:build windows

package threexui

import (
	"os"
	"os/exec"
	"path/filepath"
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
	if err := rejectBackupReparsePoint(junction); err == nil {
		t.Fatal("native Windows reparse-point check accepted a directory junction")
	}
	backupPath := filepath.Join(junction, "nested", "backup.json")
	if _, err := writeBackup(backupPath, Backup{}); err == nil {
		t.Fatal("backup creation succeeded through a directory junction")
	}
	if _, err := os.Stat(filepath.Join(target, "nested", "backup.json")); !os.IsNotExist(err) {
		t.Fatalf("backup was created through junction, stat err=%v", err)
	}
}
