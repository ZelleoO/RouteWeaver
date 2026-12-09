//go:build windows

package updaterhelper

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	waitObject0 = 0
	waitTimeout = 258
	infinite = 0xffffffff
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	openProcess = kernel32.NewProc("OpenProcess")
	waitForSingleObject = kernel32.NewProc("WaitForSingleObject")
	getFileAttributes = kernel32.NewProc("GetFileAttributesW")
	closeHandle = kernel32.NewProc("CloseHandle")
)

func Run(args []string) error {
	if len(args) != 5 {
		return errors.New("usage: routeweaver-update-helper <parent-pid> <target.exe> <staged.exe> <target.exe.previous> <ready-file>")
	}
	pid, err := strconv.ParseUint(args[0], 10, 32)
	if err != nil || pid == 0 { return errors.New("invalid parent process ID") }
	target, err := filepath.Abs(args[1]); if err != nil { return err }
	stage, err := filepath.Abs(args[2]); if err != nil { return err }
	backup, err := filepath.Abs(args[3]); if err != nil { return err }
	ready, err := filepath.Abs(args[4]); if err != nil { return err }
	dir := filepath.Dir(target)
	dirInfo, err := os.Lstat(dir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 { return errors.New("update directory must be a real directory") }
	if err := rejectReparsePoint(dir); err != nil { return fmt.Errorf("update directory: %w", err) }
	if filepath.Dir(stage) != dir || filepath.Dir(backup) != dir || filepath.Dir(ready) != dir {
		return errors.New("target, staged binary, backup and readiness file must share one directory")
	}
	if filepath.Base(target) != "routeweaver.exe" || filepath.Base(backup) != "routeweaver.exe.previous" ||
		!strings.HasPrefix(filepath.Base(stage), ".routeweaver-update-") || !strings.HasSuffix(filepath.Base(stage), ".exe") ||
		!strings.HasPrefix(filepath.Base(ready), ".routeweaver-update-ready-") {
		return errors.New("unexpected update file names")
	}
	if err := requireRegular(target); err != nil { return fmt.Errorf("target: %w", err) }
	if err := requireRegular(stage); err != nil { return fmt.Errorf("staged binary: %w", err) }
	if err := rejectReparsePoint(target); err != nil { return fmt.Errorf("target: %w", err) }
	if err := rejectReparsePoint(stage); err != nil { return fmt.Errorf("staged binary: %w", err) }
	if _, err := os.Lstat(backup); err == nil { return errors.New("previous-version backup already exists") } else if !os.IsNotExist(err) { return err }
	if err := rejectReparsePointIfExists(backup); err != nil { return fmt.Errorf("backup: %w", err) }
	handle, _, callErr := openProcess.Call(0x00100000, 0, uintptr(pid)) // SYNCHRONIZE
	if handle == 0 { return fmt.Errorf("open parent process: %w", callErr) }
	defer closeHandle.Call(handle)
	readyFile, err := os.OpenFile(ready, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil { return fmt.Errorf("create readiness signal: %w", err) }
	defer os.Remove(ready)
	if _, err := readyFile.WriteString("ready\n"); err != nil { readyFile.Close(); return err }
	if err := readyFile.Sync(); err != nil { readyFile.Close(); return err }
	if err := readyFile.Close(); err != nil { return err }

	result, _, waitErr := waitForSingleObject.Call(handle, infinite)
	if result != waitObject0 { return fmt.Errorf("wait for parent process: %w", waitErr) }
	if err := requireRegular(target); err != nil { return fmt.Errorf("target changed while waiting: %w", err) }
	if err := requireRegular(stage); err != nil { return fmt.Errorf("staged binary changed while waiting: %w", err) }
	if err := rejectReparsePoint(target); err != nil { return fmt.Errorf("target changed while waiting: %w", err) }
	if err := rejectReparsePoint(stage); err != nil { return fmt.Errorf("staged binary changed while waiting: %w", err) }
	if _, err := os.Lstat(backup); err == nil { return errors.New("backup appeared while waiting") } else if !os.IsNotExist(err) { return err }
	if err := os.Rename(target, backup); err != nil { return fmt.Errorf("move current executable to backup: %w", err) }
	if err := os.Rename(stage, target); err != nil {
		restoreErr := os.Rename(backup, target)
		return fmt.Errorf("install staged executable: %w (restore error: %v)", err, restoreErr)
	}
	if err := requireRegular(target); err != nil {
		_ = os.Remove(target)
		restoreErr := os.Rename(backup, target)
		return fmt.Errorf("installed executable failed post-check: %w (restore error: %v)", err, restoreErr)
	}
	_ = os.Remove(ready)
	return nil
}

func rejectReparsePoint(path string) error {
	ptr, err := syscall.UTF16PtrFromString(path)
	if err != nil { return err }
	attrs, _, callErr := getFileAttributes.Call(uintptr(unsafe.Pointer(ptr)))
	if uint32(attrs) == 0xffffffff { return fmt.Errorf("get file attributes: %w", callErr) }
	if uint32(attrs)&0x400 != 0 { return errors.New("reparse points are not allowed") }
	return nil
}

func rejectReparsePointIfExists(path string) error {
	if _, err := os.Lstat(path); os.IsNotExist(err) { return nil } else if err != nil { return err }
	return rejectReparsePoint(path)
}

func requireRegular(path string) error {
	info, err := os.Lstat(path)
	if err != nil { return err }
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() < 1 || info.Size() > 128<<20 {
		return fmt.Errorf("%s must be a regular non-reparse file with a valid size", filepath.Base(path))
	}
	return nil
}


// RunRollback waits for the current RouteWeaver process to exit, then restores
// the retained previous executable without attempting to replace a running EXE.
func RunRollback(args []string) error {
	if len(args) != 4 {
		return errors.New("usage: routeweaver-update-helper rollback <parent-pid> <target.exe> <target.exe.previous> <ready-file>")
	}
	pid, err := strconv.ParseUint(args[0], 10, 32)
	if err != nil || pid == 0 { return errors.New("invalid parent process ID") }
	target, err := filepath.Abs(args[1]); if err != nil { return err }
	backup, err := filepath.Abs(args[2]); if err != nil { return err }
	ready, err := filepath.Abs(args[3]); if err != nil { return err }
	dir := filepath.Dir(target)
	dirInfo, err := os.Lstat(dir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 { return errors.New("update directory must be a real directory") }
	if err := rejectReparsePoint(dir); err != nil { return fmt.Errorf("update directory: %w", err) }
	if filepath.Dir(backup) != dir || filepath.Dir(ready) != dir ||
		filepath.Base(target) != "routeweaver.exe" || filepath.Base(backup) != "routeweaver.exe.previous" ||
		!strings.HasPrefix(filepath.Base(ready), ".routeweaver-update-ready-") {
		return errors.New("unexpected rollback file names or locations")
	}
	if err := requireRegular(target); err != nil { return fmt.Errorf("target: %w", err) }
	if err := requireRegular(backup); err != nil { return fmt.Errorf("backup: %w", err) }
	for _, path := range []string{target, backup} {
		if err := rejectReparsePoint(path); err != nil { return fmt.Errorf("%s: %w", filepath.Base(path), err) }
	}
	handle, _, callErr := openProcess.Call(0x00100000, 0, uintptr(pid))
	if handle == 0 { return fmt.Errorf("open parent process: %w", callErr) }
	defer closeHandle.Call(handle)
	readyFile, err := os.OpenFile(ready, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil { return fmt.Errorf("create readiness signal: %w", err) }
	defer os.Remove(ready)
	if _, err := readyFile.WriteString("ready\n"); err != nil { readyFile.Close(); return err }
	if err := readyFile.Sync(); err != nil { readyFile.Close(); return err }
	if err := readyFile.Close(); err != nil { return err }
	result, _, waitErr := waitForSingleObject.Call(handle, infinite)
	if result != waitObject0 { return fmt.Errorf("wait for parent process: %w", waitErr) }
	if err := requireRegular(target); err != nil { return fmt.Errorf("target changed while waiting: %w", err) }
	if err := requireRegular(backup); err != nil { return fmt.Errorf("backup changed while waiting: %w", err) }
	for _, path := range []string{target, backup} {
		if err := rejectReparsePoint(path); err != nil { return fmt.Errorf("%s changed while waiting: %w", filepath.Base(path), err) }
	}
	displaced := filepath.Join(dir, fmt.Sprintf(".routeweaver-rollback-current-%d.exe", pid))
	if _, err := os.Lstat(displaced); err == nil { return errors.New("rollback temporary file already exists") } else if !os.IsNotExist(err) { return err }
	if err := os.Rename(target, displaced); err != nil { return fmt.Errorf("move current executable aside: %w", err) }
	if err := os.Rename(backup, target); err != nil {
		restoreErr := os.Rename(displaced, target)
		return fmt.Errorf("restore previous executable: %w (restore current executable error: %v)", err, restoreErr)
	}
	if err := requireRegular(target); err != nil {
		backupRestoreErr := os.Rename(target, backup)
		restoreErr := os.Rename(displaced, target)
		return fmt.Errorf("restored executable failed post-check: %w (preserve backup error: %v; restore current executable error: %v)", err, backupRestoreErr, restoreErr)
	}
	if err := os.Remove(displaced); err != nil { return fmt.Errorf("previous executable restored but old executable cleanup failed: %w", err) }
	return nil
}

// Start launches the sidecar helper and waits until it has acquired a process handle.
func Start(helper, target, stage, backup string, parentPID int) error {
	return startWithArgs(helper, filepath.Dir(target), []string{strconv.Itoa(parentPID), target, stage, backup, readinessPath(target)})
}

func StartRollback(helper, target, backup string, parentPID int) error {
	return startWithArgs(helper, filepath.Dir(target), []string{"rollback", strconv.Itoa(parentPID), target, backup, readinessPath(target)})
}

func readinessPath(target string) string {
	return filepath.Join(filepath.Dir(target), fmt.Sprintf(".routeweaver-update-ready-%d", time.Now().UnixNano()))
}

func startWithArgs(helper, dir string, args []string) error {
	if err := requireRegular(helper); err != nil { return fmt.Errorf("update helper: %w", err) }
	if err := rejectReparsePoint(helper); err != nil { return fmt.Errorf("update helper: %w", err) }
	ready := args[len(args)-1]
	cmd := exec.Command(helper, args...)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil { return fmt.Errorf("start update helper: %w", err) }
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	deadline := time.Now().Add(10*time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(ready); err == nil && string(data) == "ready\n" { return nil }
		select {
		case waitErr := <-waitDone:
			return fmt.Errorf("update helper exited before readiness: %w", waitErr)
		default:
		}
		time.Sleep(50*time.Millisecond)
	}
	_ = cmd.Process.Kill()
	<-waitDone
	return errors.New("timed out waiting for update helper readiness")
}
