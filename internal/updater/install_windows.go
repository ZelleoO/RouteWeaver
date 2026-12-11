//go:build windows

package updater

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/ZelleoO/RouteWeaver/internal/updater/transaction"
)

const (
	windowsHelperName             = "routeweaver-update-helper.exe"
	windowsRollbackManifestSuffix = ".manifest.json"
	windowsJournalSuffix           = ".update-transaction.json"
	windowsResultSuffix            = ".update-result.json"
	windowsReadySuffix             = ".update-ready"
	windowsLaunchLockSuffix        = ".update-launch-lock"
	windowsLockExclusive           = 0x2
	windowsLockFailImmediately  = 0x1
	windowsMoveFileWriteThrough = 0x8
)

var (
	updaterKernel32         = syscall.NewLazyDLL("kernel32.dll")
	updaterLockFileExProc   = updaterKernel32.NewProc("LockFileEx")
	updaterUnlockFileExProc = updaterKernel32.NewProc("UnlockFileEx")
	updaterMoveFileExProc   = updaterKernel32.NewProc("MoveFileExW")
)

func scheduleWindowsInstall(executablePath string, cliReplacement, helperReplacement []byte) error {
	return scheduleWindowsReplacement(transaction.ActionInstall, executablePath, cliReplacement, helperReplacement, helperReplacement)
}

func scheduleWindowsRollback(executablePath string) error {
	absolute, err := filepath.Abs(executablePath)
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	// Rollback inspects journals, manifests and retained binaries before it
	// reaches the common staging path. Validate every ancestor first so none
	// of those reads can be redirected through a junction/reparse point.
	if err := validateWindowsInstallDirectory(filepath.Dir(absolute)); err != nil {
		return fmt.Errorf("validate rollback installation directory: %w", err)
	}
	journalPath := absolute + windowsJournalSuffix
	if _, err := os.Lstat(journalPath); err == nil {
		return resumeWindowsTransaction(absolute, journalPath)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect transaction journal: %w", err)
	}
	cliBackupPath := absolute + ".previous"
	helperBackupPath := filepath.Join(filepath.Dir(absolute), windowsHelperName+".previous")
	cliBackup, err := readVerifiedBackup(cliBackupPath)
	if err != nil {
		return fmt.Errorf("inspect previous CLI backup: %w", err)
	}
	manifestPath := cliBackupPath + windowsRollbackManifestSuffix
	manifest, err := readWindowsRollbackManifest(manifestPath)
	if err != nil { return fmt.Errorf("inspect rollback manifest: %w", err) }
	if digestBytes(cliBackup) != manifest.PreviousCLISHA256 {
		return fmt.Errorf("previous CLI backup does not match its durable rollback manifest")
	}
	var helperBackup []byte
	if manifest.PreviousHelperSHA256 == strings.Repeat("0", 64) {
		if _, err := os.Lstat(helperBackupPath); err == nil {
			return fmt.Errorf("rollback manifest records no previous helper but a helper backup exists")
		} else if !os.IsNotExist(err) { return fmt.Errorf("inspect previous helper backup: %w", err) }
	} else {
		helperBackup, err = readVerifiedBackup(helperBackupPath)
		if err != nil { return fmt.Errorf("inspect previous helper backup: %w", err) }
		if digestBytes(helperBackup) != manifest.PreviousHelperSHA256 {
			return fmt.Errorf("previous helper backup does not match its durable rollback manifest")
		}
	}
	currentHelperPath := filepath.Join(filepath.Dir(absolute), windowsHelperName)
	currentHelper, err := readVerifiedBackup(currentHelperPath)
	if err != nil {
		return fmt.Errorf("inspect current helper rollback worker: %w", err)
	}
	currentCLIDigest, err := hashWindowsFile(absolute)
	if err != nil { return fmt.Errorf("inspect installed CLI before rollback: %w", err) }
	if currentCLIDigest != manifest.InstalledCLISHA256 || digestBytes(currentHelper) != manifest.InstalledHelperSHA256 {
		return fmt.Errorf("installed CLI/helper pair does not match its durable rollback manifest")
	}
	// The rollback worker must be the currently installed v2 helper copied to a
	// staged path. The previous helper may predate protocol v2 and must never
	// be launched as the rollback worker.
	return scheduleWindowsReplacement(transaction.ActionRollback, absolute, cliBackup, helperBackup, currentHelper)
}

func readWindowsRollbackManifest(path string) (transaction.RollbackManifest, error) {
	info, err := os.Lstat(path)
	if err != nil { return transaction.RollbackManifest{}, err }
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() < 1 || info.Size() > 4<<10 {
		return transaction.RollbackManifest{}, fmt.Errorf("rollback manifest must be a small regular non-symlink file")
	}
	if err := rejectWindowsReparsePoint(path); err != nil { return transaction.RollbackManifest{}, err }
	data, err := os.ReadFile(path)
	if err != nil { return transaction.RollbackManifest{}, err }
	return transaction.DecodeRollbackManifest(data)
}

func verifyWindowsHelperProtocolV2(path string) error {
	if err := validateWindowsExecutable(path); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, path, "protocol-version").Output()
	if err != nil {
		return fmt.Errorf("run helper protocol probe: %w", err)
	}
	if strings.TrimSpace(string(output)) != strconv.Itoa(transaction.JournalProtocolVersion) {
		return fmt.Errorf("helper protocol version is %q, want %d", strings.TrimSpace(string(output)), transaction.JournalProtocolVersion)
	}
	return nil
}

func readVerifiedBackup(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() < 1 || info.Size() > maxExtractedBinarySize {
		return nil, fmt.Errorf("backup must be a regular non-symlink file of valid size")
	}
	if err := rejectWindowsReparsePoint(path); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

func scheduleWindowsReplacement(action transaction.Action, executablePath string, cliReplacement, helperReplacement, helperWorker []byte) error {
	absolute, err := filepath.Abs(executablePath)
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	parent := filepath.Dir(absolute)
	if err := validateWindowsInstallDirectory(parent); err != nil {
		return err
	}
	if err := validateWindowsExecutable(absolute); err != nil {
		return fmt.Errorf("validate current CLI: %w", err)
	}
	helperTarget := filepath.Join(parent, windowsHelperName)
	helperCurrentDigest := strings.Repeat("0", 64)
	if err := validateWindowsExecutable(helperTarget); err == nil {
		helperCurrentDigest, err = hashWindowsFile(helperTarget)
		if err != nil {
			return fmt.Errorf("hash current helper: %w", err)
		}
	} else if action != transaction.ActionInstall || !os.IsNotExist(err) {
		return fmt.Errorf("validate current helper: %w", err)
	}
	if len(cliReplacement) == 0 || len(cliReplacement) > maxExtractedBinarySize || len(helperWorker) == 0 || len(helperWorker) > maxExtractedBinarySize {
		return fmt.Errorf("replacement CLI and helper worker must both have valid sizes")
	}
	if len(helperReplacement) == 0 && action != transaction.ActionRollback {
		return fmt.Errorf("only rollback may restore an installation without an update helper")
	}
	if len(helperReplacement) > maxExtractedBinarySize {
		return fmt.Errorf("replacement helper exceeds the maximum executable size")
	}
	journalPath := absolute + windowsJournalSuffix
	if _, err := os.Lstat(journalPath); err == nil {
		return resumeWindowsTransaction(absolute, journalPath)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect transaction journal: %w", err)
	}
	active, err := windowsTransactionActive(absolute + ".update-lock")
	if err != nil {
		return fmt.Errorf("inspect active transaction lock: %w", err)
	}
	if active {
		return fmt.Errorf("a Windows update transaction is still completing; wait for the helper to finish and retry")
	}

	cliBackup := absolute + ".previous"
	helperBackup := helperTarget + ".previous"
	rollbackManifestPath := cliBackup + windowsRollbackManifestSuffix
	if action == transaction.ActionInstall {
		if err := requireAbsent(cliBackup); err != nil {
			return fmt.Errorf("previous CLI backup: %w", err)
		}
		if err := requireAbsent(helperBackup); err != nil {
			return fmt.Errorf("previous helper backup: %w", err)
		}
		if err := requireAbsent(rollbackManifestPath); err != nil {
			return fmt.Errorf("previous rollback manifest: %w", err)
		}
	} else if action != transaction.ActionRollback {
		return fmt.Errorf("unsupported Windows update action %q", action)
	}
	resultPath := absolute + windowsResultSuffix
	readyPath := absolute + windowsReadySuffix
	if err := requireAbsent(readyPath); err != nil {
		return fmt.Errorf("update readiness marker: %w", err)
	}

	id, err := newTransactionID()
	if err != nil {
		return err
	}
	paths := transaction.Paths{
		CLITarget:         absolute,
		HelperTarget:      helperTarget,
		CLIStage:          filepath.Join(parent, ".routeweaver-update-"+id+"-cli.stage.exe"),
		HelperStage:       filepath.Join(parent, ".routeweaver-update-"+id+"-helper.stage.exe"),
		HelperWorkerStage: filepath.Join(parent, ".routeweaver-update-"+id+"-helper-worker.stage.exe"),
		HelperSelfCopy:    filepath.Join(parent, ".routeweaver-update-"+id+"-helper.self.exe"),
		CLIBackup:         cliBackup,
		HelperBackup:      helperBackup,
		CLIFailed:         filepath.Join(parent, "routeweaver-failed-"+id+".exe"),
		HelperFailed:      filepath.Join(parent, "routeweaver-update-helper-failed-"+id+".exe"),
	}
	cliCurrentDigest, err := hashWindowsFile(absolute)
	if err != nil {
		return err
	}
	if helperCurrentDigest == strings.Repeat("0", 64) && action == transaction.ActionRollback {
		return fmt.Errorf("rollback requires an installed helper and its paired backup")
	}
	cliNewDigest := digestBytes(cliReplacement)
	helperNewDigest := digestBytes(helperReplacement)
	if len(helperReplacement) == 0 {
		helperNewDigest = strings.Repeat("0", 64)
	}
	journal := transaction.Journal{
		SchemaVersion:   transaction.JournalSchemaVersion,
		ProtocolVersion: transaction.JournalProtocolVersion,
		TransactionID:   id,
		Action:          action,
		Phase:           transaction.PhasePrepared,
		CreatedUTC:      time.Now().UTC(),
		Paths:           paths,
		SHA256: transaction.Digests{
			CLINew: cliNewDigest, HelperNew: helperNewDigest, HelperWorker: digestBytes(helperWorker),
			CLIPrevious: cliCurrentDigest, HelperPrevious: helperCurrentDigest,
		},
	}
	if action == transaction.ActionRollback {
		journal.Phase = transaction.PhaseRollbackPrepared
	}
	data, err := transaction.EncodeJournal(journal)
	if err != nil {
		return err
	}

	staged := []struct {
		path string
		data []byte
	}{
		{paths.CLIStage, cliReplacement},
	}
	if len(helperReplacement) > 0 {
		staged = append(staged, struct {
			path string
			data []byte
		}{paths.HelperStage, helperReplacement})
	}
	staged = append(staged, struct {
		path string
		data []byte
	}{paths.HelperWorkerStage, helperWorker})
	for _, item := range staged {
		if err := writeWindowsExclusive(item.path, item.data); err != nil {
			cleanupWindowsStages(staged)
			return fmt.Errorf("stage verified %s: %w", filepath.Base(item.path), err)
		}
	}
	manifestCreated := false
	if action == transaction.ActionInstall {
		manifest := transaction.RollbackManifest{
			SchemaVersion: transaction.RollbackManifestSchemaVersion, TransactionID: id,
			PreviousCLISHA256: cliCurrentDigest, PreviousHelperSHA256: helperCurrentDigest,
			InstalledCLISHA256: cliNewDigest, InstalledHelperSHA256: helperNewDigest,
		}
		manifestData, err := transaction.EncodeRollbackManifest(manifest)
		if err != nil { cleanupWindowsStages(staged); return err }
		if err := writeWindowsExclusive(rollbackManifestPath, manifestData); err != nil {
			cleanupWindowsStages(staged)
			return fmt.Errorf("record rollback manifest: %w", err)
		}
		manifestCreated = true
	}
	if action == transaction.ActionRollback {
		if err := hashWindowsFileMatches(paths.HelperWorkerStage, journal.SHA256.HelperWorker); err != nil {
			cleanupWindowsStages(staged)
			return fmt.Errorf("verify staged rollback worker: %w", err)
		}
		if err := verifyWindowsHelperProtocolV2(paths.HelperWorkerStage); err != nil {
			cleanupWindowsStages(staged)
			return fmt.Errorf("paired rollback requires a staged v2 helper worker; update the helper first: %w", err)
		}
	}
	if err := createWindowsJournalExclusive(journalPath, id, data, journal); err != nil {
		if _, statErr := os.Lstat(journalPath); os.IsNotExist(statErr) {
			cleanupWindowsStages(staged)
			if manifestCreated { _ = os.Remove(rollbackManifestPath) }
		}
		return fmt.Errorf("create transaction journal: %w", err)
	}
	return launchWindowsTransaction(paths.HelperWorkerStage, action, absolute, journalPath, resultPath, readyPath)
}

func resumeWindowsTransaction(executablePath, journalPath string) error {
	if err := validateWindowsInstallDirectory(filepath.Dir(executablePath)); err != nil {
		return fmt.Errorf("validate recovery installation directory: %w", err)
	}
	info, err := os.Lstat(journalPath)
	if err != nil {
		return fmt.Errorf("inspect pending transaction journal: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() < 1 || info.Size() > 64<<10 {
		return fmt.Errorf("pending transaction journal is not a bounded regular file")
	}
	if err := rejectWindowsReparsePoint(journalPath); err != nil {
		return fmt.Errorf("pending transaction journal must not be a reparse point: %w", err)
	}
	data, err := os.ReadFile(journalPath)
	if err != nil {
		return fmt.Errorf("read pending transaction journal: %w", err)
	}
	journal, err := transaction.DecodeJournal(data)
	if err != nil {
		return fmt.Errorf("pending transaction journal is invalid; refusing to overwrite installation: %w", err)
	}
	if journal.Paths.CLITarget != executablePath || journalPath != executablePath+windowsJournalSuffix {
		return fmt.Errorf("pending transaction belongs to a different installation directory")
	}
	active, err := windowsTransactionActive(executablePath + ".update-lock")
	if err != nil {
		return fmt.Errorf("inspect active transaction lock: %w", err)
	}
	if active {
		return fmt.Errorf("a Windows update transaction is already active; wait for the helper to finish and retry")
	}
	worker := journal.Paths.HelperWorkerStage
	if err := validateWindowsExecutable(worker); err != nil || hashWindowsFileMatches(worker, journal.SHA256.HelperWorker) != nil {
		worker = journal.Paths.HelperSelfCopy
		if err := validateWindowsExecutable(worker); err != nil || hashWindowsFileMatches(worker, journal.SHA256.HelperWorker) != nil {
			worker = journal.Paths.HelperTarget
			if err := validateWindowsExecutable(worker); err != nil {
				return fmt.Errorf("no verified helper worker is available for transaction recovery: %w", err)
			}
			if err := hashWindowsFileMatches(worker, journal.SHA256.HelperWorker); err != nil {
				return fmt.Errorf("installed helper cannot recover pending transaction: %w", err)
			}
		}
	}
	return launchWindowsTransaction(worker, journal.Action, executablePath, journalPath, executablePath+windowsResultSuffix, executablePath+windowsReadySuffix)
}

func windowsTransactionActive(lockPath string) (bool, error) {
	if _, err := os.Lstat(lockPath); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if err := rejectWindowsReparsePoint(lockPath); err != nil {
		return false, err
	}
	file, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil {
		return false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("transaction lock is not a regular file")
	}
	if err := rejectWindowsReparsePoint(lockPath); err != nil {
		return false, err
	}
	var overlapped syscall.Overlapped
	r1, _, callErr := updaterLockFileExProc.Call(file.Fd(), windowsLockExclusive|windowsLockFailImmediately, 0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
	if r1 == 0 {
		if errno, ok := callErr.(syscall.Errno); ok && (errno == 33 || errno == 997) {
			return true, nil
		}
		if callErr != syscall.Errno(0) {
			return false, callErr
		}
		return false, fmt.Errorf("LockFileEx failed without a Windows error")
	}
	_, _, unlockErr := updaterUnlockFileExProc.Call(file.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
	if unlockErr != syscall.Errno(0) {
		return false, unlockErr
	}
	return false, nil
}

type windowsLaunchLock struct {
	file       *os.File
	overlapped syscall.Overlapped
}

// acquireWindowsLaunchLock serializes the short CLI-side launch handshake.
// The helper owns the separate transaction lock after it starts. Keeping this
// lock until readiness/result is observed prevents a second CLI from deleting
// or replacing the first launch's shared marker/result files.
func acquireWindowsLaunchLock(path string) (*windowsLaunchLock, error) {
	if _, err := os.Lstat(path); err == nil {
		if err := rejectWindowsReparsePoint(path); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, fmt.Errorf("updater launch lock is not a regular file")
	}
	if err := rejectWindowsReparsePoint(path); err != nil {
		_ = file.Close()
		return nil, err
	}
	lock := &windowsLaunchLock{file: file}
	r1, _, callErr := updaterLockFileExProc.Call(file.Fd(), windowsLockExclusive|windowsLockFailImmediately, 0, 1, 0, uintptr(unsafe.Pointer(&lock.overlapped)))
	if r1 == 0 {
		_ = file.Close()
		if callErr != syscall.Errno(0) {
			return nil, callErr
		}
		return nil, fmt.Errorf("another updater is already launching")
	}
	return lock, nil
}

func (l *windowsLaunchLock) release() {
	if l == nil || l.file == nil {
		return
	}
	_, _, _ = updaterUnlockFileExProc.Call(l.file.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&l.overlapped)))
	_ = l.file.Close()
	l.file = nil
}

func launchWindowsTransaction(worker string, action transaction.Action, executablePath, journalPath, resultPath, readyPath string) error {
	launchLock, err := acquireWindowsLaunchLock(executablePath + windowsLaunchLockSuffix)
	if err != nil {
		return fmt.Errorf("another RouteWeaver updater is preparing or launching: %w", err)
	}
	defer launchLock.release()

	// The lock file is opened before this point. Revalidate every installation
	// directory ancestor while holding the launch lock, so a path swap between
	// the caller's initial validation and this handshake cannot redirect the
	// shared result/readiness operations.
	if err := validateWindowsInstallDirectory(filepath.Dir(executablePath)); err != nil {
		return fmt.Errorf("revalidate installation directory under launch lock: %w", err)
	}

	// Recheck after serializing CLI launchers. A helper may have acquired its
	// transaction lock between the earlier preflight check and this handshake.
	active, err := windowsTransactionActive(executablePath + ".update-lock")
	if err != nil {
		return fmt.Errorf("inspect active transaction after launch serialization: %w", err)
	}
	if active {
		return fmt.Errorf("a Windows update transaction is already active; wait for the helper to finish and retry")
	}
	if err := removePriorResult(resultPath); err != nil {
		return err
	}
	if err := validateWindowsExecutable(worker); err != nil {
		return fmt.Errorf("validate staged helper worker: %w", err)
	}
	if err := validateExistingResult(resultPath); err != nil {
		return err
	}
	if err := clearExistingReadyMarker(readyPath); err != nil {
		return err
	}
	command := exec.Command(worker, "transaction-v2", string(action), strconv.Itoa(os.Getpid()), journalPath, resultPath, readyPath)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := command.Start(); err != nil {
		return fmt.Errorf("start staged Windows transaction helper: %w", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		ready, readyErr := windowsReadyMarkerReady(readyPath)
		if readyErr != nil {
			_ = command.Process.Kill()
			_ = command.Process.Release()
			return fmt.Errorf("inspect update readiness marker: %w", readyErr)
		}
		if ready {
			if err := command.Process.Release(); err != nil {
				_ = command.Process.Kill()
				return fmt.Errorf("release Windows transaction helper process: %w", err)
			}
			return ErrUpdateScheduled
		}
		if status, resultErr := readWindowsTransactionResult(resultPath); resultErr == nil && status.Status != "" {
			_ = command.Process.Release()
			if status.Status == "success" {
				return ErrUpdateScheduled
			}
			return fmt.Errorf("Windows transaction helper failed in phase %s: %s", status.Phase, status.Error)
		} else if resultErr != nil && !os.IsNotExist(resultErr) {
			_ = command.Process.Release()
			return fmt.Errorf("read Windows transaction result: %w", resultErr)
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = command.Process.Kill()
	_ = command.Process.Release()
	return fmt.Errorf("Windows transaction helper did not become ready within 10 seconds; journal and staged files were preserved")
}

type windowsTransactionResult struct {
	Status string `json:"status"`
	Action string `json:"action"`
	Phase  string `json:"phase"`
	Error  string `json:"error,omitempty"`
}

func validateExistingResult(path string) error {
	_, err := readWindowsTransactionResult(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func readWindowsTransactionResult(path string) (windowsTransactionResult, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return windowsTransactionResult{}, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() < 1 || info.Size() > 1<<20 {
		return windowsTransactionResult{}, fmt.Errorf("transaction result must be a regular file no larger than 1 MiB")
	}
	if err := rejectWindowsReparsePoint(path); err != nil {
		return windowsTransactionResult{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return windowsTransactionResult{}, err
	}
	var result windowsTransactionResult
	if err := json.Unmarshal(data, &result); err != nil {
		return windowsTransactionResult{}, fmt.Errorf("decode transaction result: %w", err)
	}
	if result.Status != "success" && result.Status != "error" {
		return windowsTransactionResult{}, fmt.Errorf("transaction result has unknown status %q", result.Status)
	}
	return result, nil
}

// clearExistingReadyMarker removes only a well-formed marker left by an
// earlier invocation. It must run before the helper is launched: otherwise
// the parent could mistake a stale marker for the new helper's readiness.
func windowsReadyMarkerReady(path string) (bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 64 {
		return false, fmt.Errorf("readiness marker is not a bounded regular file")
	}
	if err := rejectWindowsReparsePoint(path); err != nil {
		return false, err
	}
	if info.Size() != int64(len("ready")) {
		return false, nil
	}
	marker, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if string(marker) != "ready" {
		return false, fmt.Errorf("readiness marker has unexpected contents")
	}
	return true, nil
}

func clearExistingReadyMarker(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 64 {
		return fmt.Errorf("readiness marker is not a bounded regular file")
	}
	if err := rejectWindowsReparsePoint(path); err != nil {
		return err
	}
	marker, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(marker) != "ready" {
		return fmt.Errorf("existing readiness marker has unexpected contents")
	}
	if err := rejectWindowsReparsePoint(path); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove stale readiness marker: %w", err)
	}
	return nil
}

func validateWindowsInstallDirectory(path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve executable directory: %w", err)
	}
	current := filepath.Clean(absolute)
	for {
		info, err := os.Lstat(current)
		if err != nil {
			return fmt.Errorf("inspect executable directory component %s: %w", current, err)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("executable directory component %s must be a real directory", current)
		}
		if err := rejectWindowsReparsePoint(current); err != nil {
			return fmt.Errorf("executable directory component %s must not be a reparse point: %w", current, err)
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return nil
}

func validateWindowsExecutable(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() < 1 || info.Size() > maxExtractedBinarySize {
		return fmt.Errorf("file must be a regular non-symlink executable of valid size")
	}
	return rejectWindowsReparsePoint(path)
}

func requireAbsent(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("unexpected pre-existing file at %s", path)
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func removePriorResult(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 1<<20 {
		return fmt.Errorf("existing update result is not a regular file no larger than 1 MiB")
	}
	if err := rejectWindowsReparsePoint(path); err != nil {
		return err
	}
	return os.Remove(path)
}

func createWindowsJournalExclusive(path, transactionID string, data []byte, expected transaction.Journal) error {
	temp := path + "." + transactionID + ".tmp"
	if err := writeWindowsExclusive(temp, data); err != nil {
		return err
	}
	from, err := syscall.UTF16PtrFromString(temp)
	if err != nil {
		_ = os.Remove(temp)
		return err
	}
	to, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		_ = os.Remove(temp)
		return err
	}
	r1, _, callErr := updaterMoveFileExProc.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), windowsMoveFileWriteThrough)
	if r1 == 0 {
		_ = os.Remove(temp)
		if callErr != syscall.Errno(0) {
			return callErr
		}
		return fmt.Errorf("MoveFileExW could not create the transaction journal")
	}
	if err := validateWindowsExecutable(path); err != nil {
		return err
	}
	written, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	verified, err := transaction.DecodeJournal(written)
	if err != nil {
		return err
	}
	if verified.TransactionID != expected.TransactionID || verified.Action != expected.Action || verified.Phase != expected.Phase {
		return fmt.Errorf("created transaction journal does not match the requested transaction")
	}
	return nil
}

func writeWindowsExclusive(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = file.Close()
		if !ok {
			_ = os.Remove(path)
		}
	}()
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := rejectWindowsReparsePoint(path); err != nil {
		return err
	}
	ok = true
	return nil
}

func cleanupWindowsStages(staged []struct {
	path string
	data []byte
}) {
	for _, item := range staged {
		_ = os.Remove(item.path)
	}
}

func newTransactionID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

func digestBytes(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func hashWindowsFile(path string) (string, error) {
	if err := validateWindowsExecutable(path); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return digestBytes(data), nil
}

func hashWindowsFileMatches(path, expected string) error {
	got, err := hashWindowsFile(path)
	if err != nil {
		return err
	}
	if got != expected {
		return fmt.Errorf("SHA-256 mismatch for %s", filepath.Base(path))
	}
	return nil
}

// rejectWindowsReparsePoint checks the native Windows attribute rather than
// relying only on os.FileMode, which does not expose every reparse-backed type.
func rejectWindowsReparsePoint(path string) error {
	attributes, err := syscall.GetFileAttributes(syscall.StringToUTF16Ptr(path))
	if err != nil {
		return err
	}
	const fileAttributeReparsePoint = 0x0400
	if attributes&fileAttributeReparsePoint != 0 {
		return fmt.Errorf("reparse point is not allowed")
	}
	return nil
}
