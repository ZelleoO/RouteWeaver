//go:build windows

package updater

import (
	"os"
	"os/exec"
	"strings"
	"path/filepath"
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


func TestWindowsLegacyHelperAbsenceMarkerIsBoundToPreviousCLIDigest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "routeweaver-update-helper.exe.previous.absent")
	digest := digestBytes([]byte("previous-cli"))
	if err := os.WriteFile(path, transaction.LegacyHelperAbsenceMarker(digest), 0o600); err != nil { t.Fatal(err) }
	if err := validateWindowsLegacyHelperAbsenceMarker(path, digest); err != nil { t.Fatalf("valid marker rejected: %v", err) }
	if err := validateWindowsLegacyHelperAbsenceMarker(path, digestBytes([]byte("different-cli"))); err == nil { t.Fatal("marker must be bound to exact previous CLI backup") }
	if err := os.WriteFile(path, []byte("unknown"), 0o600); err != nil { t.Fatal(err) }
	if err := validateWindowsLegacyHelperAbsenceMarker(path, digest); err == nil { t.Fatal("malformed marker must be rejected") }
}

func TestScheduleWindowsRollbackRejectsMissingHelperBackupWithoutMarker(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "routeweaver.exe")
	if err := os.WriteFile(executable, []byte("current-cli"), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(executable+".previous", []byte("previous-cli"), 0o600); err != nil { t.Fatal(err) }
	err := scheduleWindowsRollback(executable)
	if err == nil || !strings.Contains(err.Error(), "no valid CLI-only rollback marker") {
		t.Fatalf("missing helper backup without explicit marker must fail closed, got %v", err)
	}
}

func TestScheduleWindowsRollbackRequiresCurrentHelperWorker(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "routeweaver.exe")
	if err := os.WriteFile(executable, []byte("current-cli"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executable+".previous", []byte("previous-cli"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := scheduleWindowsRollback(executable)
	if err == nil {
		t.Fatal("rollback without a previous helper must be rejected")
	}
	if !strings.Contains(err.Error(), "current helper rollback worker") {
		t.Fatalf("error should explain that a current helper is required as the rollback worker, got: %v", err)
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
