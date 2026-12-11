//go:build windows

package threexui

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"\n\t"golang.org/x/sys/windows"
)

func newBackupTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if output, err := exec.Command("icacls.exe", dir, "/inheritance:r").CombinedOutput(); err != nil {
		t.Fatalf("disable inherited ACLs on protected test directory: %v: %s", err, output)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		t.Fatalf("resolve current test user SID: %v", err)
	}
	output, err := exec.Command(
		"icacls.exe",
		dir,
		"/grant:r",
		"*S-1-5-18:(OI)(CI)(F)",
		"*S-1-5-32-544:(OI)(CI)(F)",
		"*"+user.User.Sid.String()+":(OI)(CI)(F)",
	).CombinedOutput()
	if err != nil {
		t.Fatalf("apply owner/SYSTEM/Administrators ACL to test directory: %v: %s", err, output)
	}
	return dir
}

func newBackupTestPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(newBackupTestDir(t), "backup.json")
}

func TestWriteBackupRejectsInheritedEveryoneReadAccess(t *testing.T) {
	dir := newBackupTestDir(t)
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
