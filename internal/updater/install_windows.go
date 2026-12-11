//go:build windows

package updater

import (
	"fmt"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

const windowsHelperName = "routeweaver-update-helper.exe"

func scheduleWindowsInstall(executablePath string, replacement []byte) error {
	return scheduleWindowsReplacement("install", executablePath, replacement)
}

func scheduleWindowsRollback(executablePath string) error {
	absolute, err := filepath.Abs(executablePath)
	if err != nil { return fmt.Errorf("resolve executable path: %w", err) }
	backupPath := absolute + ".previous"
	info, err := os.Lstat(backupPath)
	if err != nil { return fmt.Errorf("inspect previous-version backup: %w", err) }
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() < 1 || info.Size() > maxExtractedBinarySize {
		return fmt.Errorf("previous-version backup must be a regular non-symlink file of valid size")
	}
	backup, err := os.ReadFile(backupPath)
	if err != nil { return fmt.Errorf("read previous-version backup: %w", err) }
	return scheduleWindowsReplacement("rollback", absolute, backup)
}

func scheduleWindowsReplacement(action, executablePath string, replacement []byte) error {
	absolute, err := filepath.Abs(executablePath)
	if err != nil { return fmt.Errorf("resolve executable path: %w", err) }
	parent := filepath.Dir(absolute)
	parentInfo, err := os.Lstat(parent)
	if err != nil { return fmt.Errorf("inspect executable directory: %w", err) }
	if !parentInfo.IsDir() || parentInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("executable parent must be a real directory")
	}
	if err := rejectWindowsReparsePoint(parent); err != nil { return fmt.Errorf("executable parent must not be a reparse point: %w", err) }
	currentInfo, err := os.Lstat(absolute)
	if err != nil { return fmt.Errorf("inspect current executable: %w", err) }
	if !currentInfo.Mode().IsRegular() || currentInfo.Mode()&os.ModeSymlink != 0 || currentInfo.Size() < 1 || currentInfo.Size() > maxExtractedBinarySize {
		return fmt.Errorf("current executable must be a regular non-symlink file of valid size")
	}
	if err := rejectWindowsReparsePoint(absolute); err != nil { return fmt.Errorf("current executable must not be a reparse point: %w", err) }
	if len(replacement) == 0 || len(replacement) > maxExtractedBinarySize {
		return fmt.Errorf("replacement executable has an invalid or excessive size")
	}
	backupPath := absolute + ".previous"
	if action == "install" {
		if _, err := os.Lstat(backupPath); err == nil {
			return fmt.Errorf("previous-version backup already exists at %s; rollback or move it before updating again", backupPath)
		} else if !os.IsNotExist(err) { return fmt.Errorf("inspect previous-version backup: %w", err) }
	} else if action != "rollback" {
		return fmt.Errorf("unsupported Windows update action %q", action)
	}
	helperPath := filepath.Join(parent, windowsHelperName)
	helperInfo, err := os.Lstat(helperPath)
	if err != nil { return fmt.Errorf("Windows update helper is missing; install the complete release archive manually: %w", err) }
	if !helperInfo.Mode().IsRegular() || helperInfo.Mode()&os.ModeSymlink != 0 || helperInfo.Size() < 1 || helperInfo.Size() > maxExtractedBinarySize {
		return fmt.Errorf("Windows update helper must be a regular non-symlink executable")
	}
	if err := rejectWindowsReparsePoint(helperPath); err != nil { return fmt.Errorf("Windows update helper must not be a reparse point: %w", err) }
	resultPath := absolute + ".update-result.json"
	readyPath := absolute + ".update-ready"
	if info, err := os.Lstat(resultPath); err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 1<<20 {
			return fmt.Errorf("existing update result must be a regular non-symlink file no larger than 1 MiB")
		}
		if err := os.Remove(resultPath); err != nil { return fmt.Errorf("remove previous update result: %w", err) }
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect update result path: %w", err)
	}
	stage, err := os.CreateTemp(parent, ".routeweaver-update-*.exe")
	if err != nil { return fmt.Errorf("create staged executable: %w", err) }
	stagePath := stage.Name()
	handedOff := false
	defer func() { if !handedOff { _ = os.Remove(stagePath) } }()
	if _, err := stage.Write(replacement); err != nil { _ = stage.Close(); return fmt.Errorf("write staged executable: %w", err) }
	if err := stage.Sync(); err != nil { _ = stage.Close(); return fmt.Errorf("sync staged executable: %w", err) }
	if err := stage.Close(); err != nil { return fmt.Errorf("close staged executable: %w", err) }
	if info, err := os.Lstat(readyPath); err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 { return fmt.Errorf("existing update-ready marker is not a regular file") }
		if err := os.Remove(readyPath); err != nil { return fmt.Errorf("remove stale update-ready marker: %w", err) }
	} else if !os.IsNotExist(err) { return fmt.Errorf("inspect update-ready marker: %w", err) }
	digest := sha256.Sum256(replacement)
	command := exec.Command(helperPath, action, strconv.Itoa(os.Getpid()), absolute, stagePath, backupPath, resultPath, readyPath, hex.EncodeToString(digest[:]))
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := command.Start(); err != nil { return fmt.Errorf("start separate Windows update helper: %w", err) }
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Lstat(readyPath); err == nil {
			if err := command.Process.Release(); err != nil { _ = command.Process.Kill(); return fmt.Errorf("release Windows update helper process: %w", err) }
			handedOff = true
			return ErrUpdateScheduled
		} else if !os.IsNotExist(err) { _ = command.Process.Kill(); _ = command.Process.Release(); return fmt.Errorf("inspect update-ready marker: %w", err) }
		if _, err := os.Lstat(resultPath); err == nil { _ = command.Process.Release(); return fmt.Errorf("Windows update helper failed before readiness; inspect %s", resultPath) }
		time.Sleep(50 * time.Millisecond)
	}
	_ = command.Process.Kill()
	_ = command.Process.Release()
	return fmt.Errorf("Windows update helper did not become ready within 10 seconds")
}


// rejectWindowsReparsePoint checks the native Windows attribute rather than
// relying only on os.FileMode, which does not expose every reparse-backed type.
func rejectWindowsReparsePoint(path string) error {
	attributes, err := syscall.GetFileAttributes(syscall.StringToUTF16Ptr(path))
	if err != nil { return err }
	const fileAttributeReparsePoint = 0x0400
	if attributes&fileAttributeReparsePoint != 0 { return fmt.Errorf("reparse point is not allowed") }
	return nil
}
