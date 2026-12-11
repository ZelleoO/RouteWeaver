//go:build windows

// routeweaver-update-helper performs a journaled CLI/helper pair replacement after its parent exits.
// Keep this command's argument and file-operation protocol backwards compatible.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/ZelleoO/RouteWeaver/internal/updater/transaction"
)

const maxBinarySize = 128 << 20

var helperBuildID = "unversioned"

type result struct {
	Status string `json:"status"`
	Action string `json:"action"`
	Phase  string `json:"phase,omitempty"`
	Error  string `json:"error,omitempty"`
}

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Printf("RouteWeaver update helper %s\n", helperBuildID)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "protocol-version" {
		fmt.Println(transaction.JournalProtocolVersion)
		return
	}
	if err := run(os.Args[1:]); err != nil {
		writeFailureResult(os.Args[1:], err)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// writeFailureResult only writes to the result path derived from the target.
// Never trust the caller-supplied result path on an early validation failure.
func writeFailureResult(args []string, failure error) {
	helperExecutable, err := os.Executable()
	if err != nil {
		return
	}
	writeFailureResultInDirectory(args, failure, filepath.Dir(helperExecutable))
}

func writeFailureResultInDirectory(args []string, failure error, helperDir string) {
	if len(args) != 8 || failure == nil {
		return
	}
	if args[0] != "install" && args[0] != "rollback" {
		return
	}
	target, err := filepath.Abs(args[2])
	if err != nil {
		return
	}
	helperDir, err = filepath.Abs(helperDir)
	if err != nil || filepath.Dir(target) != helperDir {
		return
	}
	resultPath, err := filepath.Abs(args[5])
	if err != nil || resultPath != target+".update-result.json" {
		return
	}
	_ = writeResult(resultPath, result{Status: "error", Action: args[0], Error: failure.Error()})
}

func run(args []string) error {
	if len(args) > 0 && args[0] == transactionProtocolArg {
		return runTransactionV2(args[1:])
	}
	if len(args) != 8 {
		return errors.New("usage: routeweaver-update-helper <install|rollback> <parent-pid> <target> <staged> <backup> <result> <ready-marker> <sha256>")
	}
	action := args[0]
	if action != "install" && action != "rollback" {
		return fmt.Errorf("unsupported update action %q", action)
	}
	pid, err := strconv.ParseUint(args[1], 10, 32)
	if err != nil || pid == 0 {
		return errors.New("invalid parent process ID")
	}
	target, err := filepath.Abs(args[2])
	if err != nil {
		return err
	}
	staged, err := filepath.Abs(args[3])
	if err != nil {
		return err
	}
	backup, err := filepath.Abs(args[4])
	if err != nil {
		return err
	}
	resultPath, err := filepath.Abs(args[5])
	if err != nil {
		return err
	}
	readyPath, err := filepath.Abs(args[6])
	if err != nil {
		return err
	}
	dir := filepath.Dir(target)
	helperExecutable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve helper executable path: %w", err)
	}
	if err := validateRegularFile(helperExecutable, false); err != nil {
		return fmt.Errorf("validate running helper executable: %w", err)
	}
	helperDir, err := filepath.Abs(filepath.Dir(helperExecutable))
	if err != nil || helperDir != dir {
		return errors.New("target must be in the helper executable directory")
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect executable directory: %w", err)
	}
	if !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("executable parent must be a real directory")
	}
	if err := rejectReparsePoint(dir); err != nil {
		return fmt.Errorf("executable directory must not be a reparse point: %w", err)
	}
	if filepath.Dir(staged) != dir || filepath.Dir(backup) != dir || filepath.Dir(resultPath) != dir || filepath.Dir(readyPath) != dir {
		return errors.New("target, staged file, backup and result must be in the same directory")
	}
	if backup != target+".previous" {
		return errors.New("backup path does not match the expected executable backup")
	}
	if resultPath != target+".update-result.json" {
		return errors.New("unexpected update result path")
	}
	if err := waitForParent(uint32(pid), readyPath); err != nil {
		return fmt.Errorf("wait for RouteWeaver process: %w", err)
	}
	if err := validateRegularFile(target, false); err != nil {
		return fmt.Errorf("validate current executable: %w", err)
	}
	if err := validateRegularFile(staged, false); err != nil {
		return fmt.Errorf("validate staged executable: %w", err)
	}
	if err := validateRegularFile(backup, action == "install"); err != nil {
		return fmt.Errorf("validate backup: %w", err)
	}
	expectedDigest := args[7]
	if len(expectedDigest) != 64 {
		return errors.New("expected staged binary SHA-256 must contain 64 hexadecimal characters")
	}
	if _, err := hex.DecodeString(expectedDigest); err != nil {
		return fmt.Errorf("invalid expected staged binary SHA-256: %w", err)
	}
	stagedDigest, err := hashFile(staged)
	if err != nil {
		return fmt.Errorf("hash staged executable: %w", err)
	}
	if !strings.EqualFold(stagedDigest, expectedDigest) {
		return errors.New("staged executable SHA-256 does not match the verified payload")
	}
	if action == "install" {
		if err := copyExclusive(target, backup); err != nil {
			return fmt.Errorf("preserve previous executable: %w", err)
		}
	} else {
		failed := target + ".failed"
		if err := copyExclusive(target, failed); err != nil {
			return fmt.Errorf("preserve current executable for rollback recovery: %w", err)
		}
	}
	if err := os.Rename(staged, target); err != nil {
		return fmt.Errorf("replace executable after parent exit: %w", err)
	}
	if action == "rollback" {
		if err := os.Remove(backup); err != nil {
			return fmt.Errorf("previous executable restored but backup could not be removed: %w", err)
		}
	}
	return writeResult(resultPath, result{Status: "success", Action: action})
}

func waitForParent(pid uint32, readyPath string) error {
	handle, err := syscall.OpenProcess(0x00100000, false, pid) // SYNCHRONIZE
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(handle)
	ready, err := os.OpenFile(readyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create helper readiness marker: %w", err)
	}
	if _, err := ready.WriteString("ready"); err != nil {
		_ = ready.Close()
		_ = os.Remove(readyPath)
		return err
	}
	if err := ready.Sync(); err != nil {
		_ = ready.Close()
		_ = os.Remove(readyPath)
		return err
	}
	if err := ready.Close(); err != nil {
		_ = os.Remove(readyPath)
		return err
	}
	defer os.Remove(readyPath)
	status, err := syscall.WaitForSingleObject(handle, 0xffffffff) // INFINITE
	if err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("unexpected process wait status 0x%x", status)
	}
	return nil
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, io.LimitReader(file, maxBinarySize+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
func validateRegularFile(path string, allowMissing bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		if allowMissing && os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() < 1 || info.Size() > maxBinarySize {
		return errors.New("file must be a regular non-symlink file of valid size")
	}
	if err := rejectReparsePoint(path); err != nil {
		return fmt.Errorf("file must not be a reparse point: %w", err)
	}
	return nil
}

func rejectReparsePoint(path string) error {
	attributes, err := syscall.GetFileAttributes(syscall.StringToUTF16Ptr(path))
	if err != nil {
		return err
	}
	const fileAttributeReparsePoint = 0x0400
	if attributes&fileAttributeReparsePoint != 0 {
		return errors.New("reparse point is not allowed")
	}
	return nil
}

func copyExclusive(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = out.Close()
		if !ok {
			_ = os.Remove(destination)
		}
	}()
	written, err := io.Copy(out, io.LimitReader(in, maxBinarySize+1))
	if err != nil {
		return err
	}
	if written < 1 || written > maxBinarySize {
		return errors.New("file size is invalid or exceeds limit")
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

func writeResult(path string, value result) error {
	valueBytes, err := json.Marshal(value)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(append(valueBytes, '\n')); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return err
	}
	return file.Close()
}
