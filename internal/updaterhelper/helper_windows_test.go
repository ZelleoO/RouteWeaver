//go:build windows

package updaterhelper

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRunHelperSubprocess(t *testing.T) {
	raw := os.Getenv("ROUTEWEAVER_TEST_HELPER_ARGS")
	if raw == "" {
		return
	}
	if err := Run(strings.Split(raw, "\n")); err != nil {
		fmt.Fprintln(os.Stderr, "helper subprocess Run failed:", err)
		os.Exit(2)
	}
	os.Exit(0)
}

func TestRunRollbackHelperSubprocess(t *testing.T) {
	raw := os.Getenv("ROUTEWEAVER_TEST_ROLLBACK_ARGS")
	if raw == "" { return }
	if err := RunRollback(strings.Split(raw, "\n")); err != nil {
		fmt.Fprintln(os.Stderr, "helper subprocess RunRollback failed:", err)
		os.Exit(2)
	}
	os.Exit(0)
}

func startHeldParent(t *testing.T) *exec.Cmd {
	t.Helper()
	// Use a separate OS process rather than another Go test process. The
	// helper must observe a process handle that remains signaled only after
	// this process is explicitly terminated by the test.
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "Start-Sleep -Seconds 120")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil { t.Fatalf("start held parent: %v", err) }
	return cmd
}

func startHelperProcess(t *testing.T, parentPID int, target, stage, backup, ready string) *exec.Cmd {
	t.Helper()
	args := []string{strconv.Itoa(parentPID), target, stage, backup, ready}
	cmd := exec.Command(os.Args[0], "-test.v", "-test.run=^TestRunHelperSubprocess$")
	cmd.Env = append(os.Environ(), "ROUTEWEAVER_TEST_HELPER_ARGS="+strings.Join(args, "\n"))
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil { t.Fatalf("start helper subprocess: %v", err) }
	return cmd
}

func TestHelperRollbackWaitsForParentAndRestoresBackup(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "routeweaver.exe")
	backup := target + ".previous"
	ready := filepath.Join(dir, ".routeweaver-update-ready-rollback-test")
	if err := os.WriteFile(target, []byte("new-binary"), 0600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(backup, []byte("old-binary"), 0600); err != nil { t.Fatal(err) }
	parent := startHeldParent(t)
	args := []string{strconv.Itoa(parent.Process.Pid), target, backup, ready}
	helper := exec.Command(os.Args[0], "-test.v", "-test.run=^TestRunRollbackHelperSubprocess$")
	helper.Env = append(os.Environ(), "ROUTEWEAVER_TEST_ROLLBACK_ARGS="+strings.Join(args, "\n"))
	helper.Stdout, helper.Stderr = os.Stdout, os.Stderr
	if err := helper.Start(); err != nil { t.Fatalf("start rollback helper: %v", err) }
	helperDone := waitForReady(t, helper, ready)
	if got, _ := os.ReadFile(target); string(got) != "new-binary" { t.Fatalf("target changed before parent exit: %q", got) }
	if err := parent.Process.Kill(); err != nil { t.Fatalf("stop parent: %v", err) }
	_ = parent.Wait()
	if err := <-helperDone; err != nil { t.Fatalf("rollback helper failed: %v", err) }
	if got, err := os.ReadFile(target); err != nil || string(got) != "old-binary" { t.Fatalf("restored target = %q, err=%v", got, err) }
	if _, err := os.Lstat(backup); !os.IsNotExist(err) { t.Fatalf("backup should be consumed, got %v", err) }
}

func waitForReady(t *testing.T, helper *exec.Cmd, ready string) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- helper.Wait() }()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(ready); err == nil && string(data) == "ready\n" { return done }
		select { case err := <-done: t.Fatalf("helper exited before readiness: %v", err); default: }
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("helper did not signal readiness")
	return done
}

func TestHelperWaitsForParentThenPromotesAndKeepsBackup(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "routeweaver.exe")
	stage := filepath.Join(dir, ".routeweaver-update-test.exe")
	backup := target + ".previous"
	ready := filepath.Join(dir, ".routeweaver-update-ready-test")
	if err := os.WriteFile(target, []byte("old-binary"), 0600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(stage, []byte("new-binary"), 0600); err != nil { t.Fatal(err) }

	parent := startHeldParent(t)
	helper := startHelperProcess(t, parent.Process.Pid, target, stage, backup, ready)
	helperDone := waitForReady(t, helper, ready)
	if got, _ := os.ReadFile(target); string(got) != "old-binary" { t.Fatalf("target changed before parent exit: %q", got) }
	if err := parent.Process.Kill(); err != nil { t.Fatalf("stop parent: %v", err) }
	_ = parent.Wait()
	if err := <-helperDone; err != nil { t.Fatalf("helper failed: %v", err) }

	if got, err := os.ReadFile(target); err != nil || string(got) != "new-binary" { t.Fatalf("promoted target = %q, err=%v", got, err) }
	if got, err := os.ReadFile(backup); err != nil || string(got) != "old-binary" { t.Fatalf("backup = %q, err=%v", got, err) }
	if _, err := os.Lstat(stage); !os.IsNotExist(err) { t.Fatalf("stage should be moved, got %v", err) }
	if _, err := os.Lstat(ready); !os.IsNotExist(err) { t.Fatalf("readiness marker should be removed, got %v", err) }
}

func TestHelperRestoresOriginalWhenStageDisappearsAfterReadiness(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "routeweaver.exe")
	stage := filepath.Join(dir, ".routeweaver-update-rollback.exe")
	backup := target + ".previous"
	ready := filepath.Join(dir, ".routeweaver-update-ready-rollback")
	if err := os.WriteFile(target, []byte("original"), 0600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(stage, []byte("staged"), 0600); err != nil { t.Fatal(err) }

	parent := startHeldParent(t)
	helper := startHelperProcess(t, parent.Process.Pid, target, stage, backup, ready)
	helperDone := waitForReady(t, helper, ready)
	if err := os.Remove(stage); err != nil { t.Fatal(err) }
	if err := parent.Process.Kill(); err != nil { t.Fatalf("stop parent: %v", err) }
	_ = parent.Wait()
	if err := <-helperDone; err == nil { t.Fatal("expected helper to report failed promotion") }

	if got, err := os.ReadFile(target); err != nil || string(got) != "original" { t.Fatalf("original executable not restored: %q, err=%v", got, err) }
	if _, err := os.Lstat(backup); !os.IsNotExist(err) { t.Fatalf("backup should be restored to target, got %v", err) }
}

func TestHelperRefusesExistingBackup(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "routeweaver.exe")
	stage := filepath.Join(dir, ".routeweaver-update-existing.exe")
	backup := target + ".previous"
	ready := filepath.Join(dir, ".routeweaver-update-ready-existing")
	for path, data := range map[string]string{target:"current", stage:"staged", backup:"preserve"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil { t.Fatal(err) }
	}
	parent := startHeldParent(t)
	helper := startHelperProcess(t, parent.Process.Pid, target, stage, backup, ready)
	if err := helper.Wait(); err == nil { t.Fatal("expected existing backup refusal") }
	_ = parent.Process.Kill()
	_ = parent.Wait()
	if got, _ := os.ReadFile(backup); string(got) != "preserve" { t.Fatalf("existing backup was changed: %q", got) }
	if _, err := os.Lstat(ready); !os.IsNotExist(err) { t.Fatalf("helper must not signal readiness after refusal: %v", err) }
}

func TestRejectReparsePointRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "link")
	if err := os.WriteFile(target, []byte("target"), 0600); err != nil { t.Fatal(err) }
	if err := os.Symlink(target, link); err != nil { t.Skipf("symlink creation unavailable: %v", err) }
	if err := rejectReparsePoint(link); err == nil || !strings.Contains(err.Error(), "reparse") {
		t.Fatalf("expected reparse-point rejection, got %v", err)
	}
}
