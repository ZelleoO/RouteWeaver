//go:build windows

package updater

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/ZelleoO/RouteWeaver/internal/updater/transaction"
)

func TestWindowsTransactionActiveDetectsHeldInstallationLock(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_LOCK_TEST_CHILD") == "1" {
		path := os.Getenv("ROUTEWEAVER_LOCK_TEST_PATH")
		ready := os.Getenv("ROUTEWEAVER_LOCK_TEST_READY")
		release := os.Getenv("ROUTEWEAVER_LOCK_TEST_RELEASE")
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		var overlapped syscall.Overlapped
		r1, _, callErr := updaterLockFileExProc.Call(file.Fd(), windowsLockExclusive|windowsLockFailImmediately, 0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
		if r1 == 0 {
			t.Fatalf("child acquire installation lock: %v", callErr)
		}
		defer updaterUnlockFileExProc.Call(file.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
		if err := os.WriteFile(ready, []byte("ready"), 0o600); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(release); err == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("parent did not release lock-test child")
	}

	dir := t.TempDir()
	lockPath := filepath.Join(dir, "routeweaver.exe.update-lock")
	readyPath := filepath.Join(dir, "ready")
	releasePath := filepath.Join(dir, "release")
	active, err := windowsTransactionActive(lockPath)
	if err != nil || active {
		t.Fatalf("missing lock should be inactive, active=%v err=%v", active, err)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestWindowsTransactionActiveDetectsHeldInstallationLock$")
	child.Env = append(os.Environ(),
		"ROUTEWEAVER_LOCK_TEST_CHILD=1",
		"ROUTEWEAVER_LOCK_TEST_PATH="+lockPath,
		"ROUTEWEAVER_LOCK_TEST_READY="+readyPath,
		"ROUTEWEAVER_LOCK_TEST_RELEASE="+releasePath,
	)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.WriteFile(releasePath, []byte("release"), 0o600)
		_ = child.Wait()
	}()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(readyPath); err == nil {
			active, lockErr := windowsTransactionActive(lockPath)
			if lockErr != nil || !active {
				t.Fatalf("held child lock should be reported active, active=%v err=%v", active, lockErr)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("lock-test child did not signal readiness")
}

func TestClearExistingReadyMarkerRemovesOnlyValidStaleMarker(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "routeweaver.exe.update-ready")
	if err := clearExistingReadyMarker(path); err != nil {
		t.Fatalf("missing marker should be accepted: %v", err)
	}
	if err := os.WriteFile(path, []byte("ready"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := clearExistingReadyMarker(path); err != nil {
		t.Fatalf("valid stale marker should be removed: %v", err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("stale marker still exists, stat error=%v", err)
	}
}

func TestClearExistingReadyMarkerRejectsUnexpectedContents(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "routeweaver.exe.update-ready")
	if err := os.WriteFile(path, []byte("not-ready"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := clearExistingReadyMarker(path); err == nil {
		t.Fatal("expected malformed stale marker to be rejected")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("malformed marker should be preserved for diagnosis: %v", err)
	}
}

func TestWindowsReadyMarkerRequiresCompleteMarker(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "routeweaver.exe.update-ready")
	ready, err := windowsReadyMarkerReady(path)
	if err != nil || ready {
		t.Fatalf("missing marker should not be ready: ready=%v err=%v", ready, err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ready, err = windowsReadyMarkerReady(path)
	if err != nil || ready {
		t.Fatalf("partially written marker should not be ready: ready=%v err=%v", ready, err)
	}
	if err := os.WriteFile(path, []byte("ready"), 0o600); err != nil {
		t.Fatal(err)
	}
	ready, err = windowsReadyMarkerReady(path)
	if err != nil || !ready {
		t.Fatalf("complete marker should be ready: ready=%v err=%v", ready, err)
	}
}


func TestWindowsRollbackManifestRejectsModifiedPreviousCLIBinary(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "routeweaver.exe.previous.manifest.json")
	manifest := transaction.RollbackManifest{SchemaVersion: transaction.RollbackManifestSchemaVersion, TransactionID: strings.Repeat("a", 32), PreviousCLISHA256: digestBytes([]byte("previous-cli")), PreviousHelperSHA256: strings.Repeat("0", 64), InstalledCLISHA256: digestBytes([]byte("current-cli")), InstalledHelperSHA256: digestBytes([]byte("current-helper"))}
	data, err := transaction.EncodeRollbackManifest(manifest)
	if err != nil { t.Fatal(err) }
	if err := os.WriteFile(path, data, 0o600); err != nil { t.Fatal(err) }
	if got, err := readWindowsRollbackManifest(path); err != nil || got.PreviousCLISHA256 != manifest.PreviousCLISHA256 { t.Fatalf("valid manifest rejected: %+v %v", got, err) }
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil { t.Fatal(err) }
	if _, err := readWindowsRollbackManifest(path); err == nil { t.Fatal("malformed rollback manifest must be rejected") }
}

func TestScheduleWindowsRollbackRejectsModifiedPreviousCLIBinary(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "routeweaver.exe")
	if err := os.WriteFile(executable, []byte("current-cli"), 0o600); err != nil { t.Fatal(err) }
	backup := []byte("modified-previous-cli")
	if err := os.WriteFile(executable+".previous", backup, 0o600); err != nil { t.Fatal(err) }
	manifest := transaction.RollbackManifest{SchemaVersion: transaction.RollbackManifestSchemaVersion, TransactionID: strings.Repeat("a", 32), PreviousCLISHA256: digestBytes([]byte("expected-previous-cli")), PreviousHelperSHA256: strings.Repeat("0", 64), InstalledCLISHA256: digestBytes([]byte("current-cli")), InstalledHelperSHA256: digestBytes([]byte("current-helper"))}
	data, err := transaction.EncodeRollbackManifest(manifest)
	if err != nil { t.Fatal(err) }
	if err := os.WriteFile(executable+".previous"+windowsRollbackManifestSuffix, data, 0o600); err != nil { t.Fatal(err) }
	if err := scheduleWindowsRollback(executable); err == nil || !strings.Contains(err.Error(), "does not match its durable rollback manifest") { t.Fatalf("tampered backup must fail closed, got %v", err) }
}

func TestScheduleWindowsRollbackRejectsModifiedPreviousHelperBinary(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "routeweaver.exe")
	if err := os.WriteFile(executable, []byte("current-cli"), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(executable+".previous", []byte("previous-cli"), 0o600); err != nil { t.Fatal(err) }
	helperTarget := filepath.Join(dir, windowsHelperName)
	if err := os.WriteFile(helperTarget, []byte("current-helper"), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(helperTarget+".previous", []byte("modified-previous-helper"), 0o600); err != nil { t.Fatal(err) }
	manifest := transaction.RollbackManifest{
		SchemaVersion: transaction.RollbackManifestSchemaVersion, TransactionID: strings.Repeat("a", 32),
		PreviousCLISHA256: digestBytes([]byte("previous-cli")), PreviousHelperSHA256: digestBytes([]byte("expected-previous-helper")),
		InstalledCLISHA256: digestBytes([]byte("current-cli")), InstalledHelperSHA256: digestBytes([]byte("current-helper")),
	}
	data, err := transaction.EncodeRollbackManifest(manifest)
	if err != nil { t.Fatal(err) }
	if err := os.WriteFile(executable+".previous"+windowsRollbackManifestSuffix, data, 0o600); err != nil { t.Fatal(err) }
	if err := scheduleWindowsRollback(executable); err == nil || !strings.Contains(err.Error(), "does not match its durable rollback manifest") {
		t.Fatalf("tampered helper backup must fail closed, got %v", err)
	}
}

func TestScheduleWindowsRollbackRequiresManifest(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "routeweaver.exe")
	if err := os.WriteFile(executable, []byte("current-cli"), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(executable+".previous", []byte("previous-cli"), 0o600); err != nil { t.Fatal(err) }
	err := scheduleWindowsRollback(executable)
	if err == nil || !strings.Contains(err.Error(), "rollback manifest") {
		t.Fatalf("rollback without a durable manifest must be rejected, got: %v", err)
	}
}

// TestValidateWindowsInstallDirectoryRejectsReparsePointInParentChain ensures
// the CLI rejects a junction/symlink ancestor before writing staging files.
func TestValidateWindowsInstallDirectoryRejectsReparsePointInParentChain(t *testing.T) {
	root := t.TempDir()
	realParent := filepath.Join(root, "real-parent")
	if err := os.Mkdir(realParent, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked-parent")
	if err := os.Symlink(realParent, link); err != nil {
		t.Skipf("creating a Windows directory symlink requires privileges or Developer Mode: %v", err)
	}
	target := filepath.Join(link, "install")
	if err := os.Mkdir(filepath.Join(realParent, "install"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := validateWindowsInstallDirectory(target); err == nil {
		t.Fatal("expected a reparse-point ancestor to be rejected")
	}
}

func TestValidateWindowsInstallDirectoryAcceptsOrdinaryNestedDirectory(t *testing.T) {
	target := filepath.Join(t.TempDir(), "one", "two")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := validateWindowsInstallDirectory(target); err != nil {
		t.Fatalf("ordinary nested directory should be accepted: %v", err)
	}
}

// Rollback must reject a reparse-backed ancestor before reading a journal,
// manifest, backup or installed helper through that path.
func TestScheduleWindowsRollbackRejectsReparsePointBeforeInspectingFiles(t *testing.T) {
	root := t.TempDir()
	realParent := filepath.Join(root, "real-parent")
	if err := os.Mkdir(realParent, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked-parent")
	if err := os.Symlink(realParent, link); err != nil {
		t.Skipf("creating a Windows directory symlink requires privileges or Developer Mode: %v", err)
	}
	installDir := filepath.Join(realParent, "install")
	if err := os.Mkdir(installDir, 0o700); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(link, "install", "routeweaver.exe")
	err := scheduleWindowsRollback(executable)
	if err == nil || !strings.Contains(err.Error(), "validate rollback installation directory") {
		t.Fatalf("rollback must validate the installation directory before inspecting files, got: %v", err)
	}
}

// Recovery is also a public internal entry point; it must not read journal or
// helper data until the complete installation directory chain is validated.
func TestResumeWindowsTransactionRejectsReparsePointBeforeReadingJournal(t *testing.T) {
	root := t.TempDir()
	realParent := filepath.Join(root, "real-parent")
	if err := os.Mkdir(realParent, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked-parent")
	if err := os.Symlink(realParent, link); err != nil {
		t.Skipf("creating a Windows directory symlink requires privileges or Developer Mode: %v", err)
	}
	installDir := filepath.Join(realParent, "install")
	if err := os.Mkdir(installDir, 0o700); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(link, "install", "routeweaver.exe")
	err := resumeWindowsTransaction(executable, executable+windowsJournalSuffix)
	if err == nil || !strings.Contains(err.Error(), "validate recovery installation directory") {
		t.Fatalf("recovery must validate the installation directory before reading journal, got: %v", err)
	}
}


// TestWindowsLaunchLockRejectsConcurrentCLIAndReleases verifies that only one
// CLI can mutate the shared readiness/result handshake at a time.
func TestWindowsLaunchLockRejectsConcurrentCLIAndReleases(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_LAUNCH_LOCK_TEST_CHILD") == "1" {
		path := os.Getenv("ROUTEWEAVER_LAUNCH_LOCK_TEST_PATH")
		ready := os.Getenv("ROUTEWEAVER_LAUNCH_LOCK_TEST_READY")
		release := os.Getenv("ROUTEWEAVER_LAUNCH_LOCK_TEST_RELEASE")
		lock, err := acquireWindowsLaunchLock(path)
		if err != nil {
			t.Fatalf("child acquire launch lock: %v", err)
		}
		defer lock.release()
		if err := os.WriteFile(ready, []byte("ready"), 0o600); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(release); err == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("parent did not release launch-lock child")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "routeweaver.exe.update-launch-lock")
	ready := filepath.Join(dir, "ready")
	release := filepath.Join(dir, "release")
	child := exec.Command(os.Args[0], "-test.run=^TestWindowsLaunchLockRejectsConcurrentCLIAndReleases$")
	child.Env = append(os.Environ(),
		"ROUTEWEAVER_LAUNCH_LOCK_TEST_CHILD=1",
		"ROUTEWEAVER_LAUNCH_LOCK_TEST_PATH="+path,
		"ROUTEWEAVER_LAUNCH_LOCK_TEST_READY="+ready,
		"ROUTEWEAVER_LAUNCH_LOCK_TEST_RELEASE="+release,
	)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.WriteFile(release, []byte("release"), 0o600)
		_ = child.Wait()
	}()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(ready); err == nil {
			if lock, err := acquireWindowsLaunchLock(path); err == nil {
				lock.release()
				t.Fatal("second CLI acquired the launch lock while the first was waiting")
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(ready); err != nil {
		t.Fatal("launch-lock child did not signal readiness")
	}
	_ = os.WriteFile(release, []byte("release"), 0o600)
	if err := child.Wait(); err != nil {
		t.Fatalf("launch-lock child failed: %v", err)
	}
	lock, err := acquireWindowsLaunchLock(path)
	if err != nil {
		t.Fatalf("launch lock was not released after first CLI exited: %v", err)
	}
	lock.release()
}
