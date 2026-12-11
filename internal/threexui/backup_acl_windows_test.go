//go:build windows

package threexui

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWriteBackupRejectsInheritedEveryoneReadAccess(t *testing.T) {
	dir := t.TempDir()
	output, err := exec.Command("icacls.exe", dir, "/grant", "*S-1-1-0:(OI)(CI)(R)").CombinedOutput()
	if err != nil {
		t.Skipf("cannot add an Everyone read ACE to the test directory: %v: %s", err, output)
	}

	backupPath := filepath.Join(dir, "backup.json")
	if _, err := writeBackup(backupPath, Backup{}); err == nil {
		t.Fatal("backup creation succeeded although its inherited DACL grants Everyone read access")
	}
	if _, err := os.Lstat(backupPath); !os.IsNotExist(err) {
		t.Fatalf("rejected backup file was not removed: stat err=%v", err)
	}
}
