//go:build windows

package main

import (
	"crypto/rand"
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
	"time"
	"unsafe"

	"github.com/ZelleoO/RouteWeaver/internal/updater/transaction"
)

const (
	transactionProtocolArg   = "transaction-v2"
	moveFileReplaceExisting  = 0x1
	moveFileDelayUntilReboot = 0x4
	moveFileWriteThrough     = 0x8
	lockFileFailImmediately  = 0x1
	lockFileExclusive        = 0x2
)

var (
	kernel32                        = syscall.NewLazyDLL("kernel32.dll")
	moveFileExProc                  = kernel32.NewProc("MoveFileExW")
	lockFileExProc                  = kernel32.NewProc("LockFileEx")
	unlockFileExProc                = kernel32.NewProc("UnlockFileEx")
	removeTransactionFile           = os.Remove
	scheduleTransactionFileDeletion = scheduleDeleteAfterReboot
	writeJournalTemporaryFile       = writeExclusiveFile
	replaceTransactionJournalFile   = moveFileReplaceWriteThrough
	replaceTransactionBinaryFile    = moveFileReplaceWriteThrough
	waitBeforeBinaryReplaceRetry    = time.Sleep
)

type transactionLock struct {
	file       *os.File
	overlapped syscall.Overlapped
}

func runTransactionV2(args []string) (retErr error) {
	if len(args) != 5 {
		return errors.New("usage: routeweaver-update-helper transaction-v2 <install|rollback> <parent-pid> <journal> <result> <ready-marker>")
	}
	action := transaction.Action(args[0])
	if action != transaction.ActionInstall && action != transaction.ActionRollback {
		return fmt.Errorf("unsupported transaction action %q", action)
	}
	pid, err := strconv.ParseUint(args[1], 10, 32)
	if err != nil || pid == 0 {
		return errors.New("invalid parent process ID")
	}
	journalPath, err := filepath.Abs(args[2])
	if err != nil {
		return err
	}
	// The journal itself is an untrusted on-disk input. Validate its parent
	// chain before opening it; validating the directory only after decoding
	// would already have followed a potentially redirected path.
	if filepath.Base(journalPath) != "routeweaver.exe.update-transaction.json" {
		return errors.New("unexpected transaction journal filename")
	}
	if err := validateTransactionDirectory(filepath.Dir(journalPath)); err != nil {
		return fmt.Errorf("validate journal directory before reading: %w", err)
	}
	resultPath, err := filepath.Abs(args[3])
	if err != nil {
		return err
	}
	readyPath, err := filepath.Abs(args[4])
	if err != nil {
		return err
	}

	journal, err := readTransactionJournal(journalPath)
	if err != nil {
		return err
	}
	if journal.Action != action {
		return errors.New("transaction action does not match the journal")
	}
	dir := filepath.Dir(journal.Paths.CLITarget)
	if err := validateTransactionDirectory(dir); err != nil {
		return fmt.Errorf("validate installation directory: %w", err)
	}
	if filepath.Dir(journalPath) != dir || journalPath != journal.Paths.CLITarget+".update-transaction.json" ||
		resultPath != journal.Paths.CLITarget+".update-result.json" || readyPath != journal.Paths.CLITarget+".update-ready" {
		return errors.New("transaction control paths do not match the validated installation directory")
	}
	lock, err := acquireTransactionLock(journal.Paths.CLITarget + ".update-lock")
	if err != nil {
		return fmt.Errorf("another update transaction is active: %w", err)
	}
	defer lock.release()

	// The installation directory was checked before opening the lock. Recheck
	// the entire path chain while holding it: an ancestor could have been
	// replaced by a reparse point between the first check and lock acquisition.
	// All subsequent journal and binary operations must remain inside the
	// originally validated real directory.
	if err := validateTransactionDirectory(dir); err != nil {
		return fmt.Errorf("revalidate installation directory under transaction lock: %w", err)
	}

	// The journal may have advanced after the first read but before this worker
	// acquired the lock. Re-read it under the lock so a delayed worker cannot
	// replay a stale phase after another worker has already committed.
	lockedJournal, err := readTransactionJournal(journalPath)
	if err != nil {
		return fmt.Errorf("re-read transaction journal under lock: %w", err)
	}
	if !sameTransactionIdentity(journal, lockedJournal) {
		return errors.New("transaction journal identity changed while acquiring the lock")
	}
	journal = lockedJournal
	if err := cleanupOrphanedJournalTemps(journalPath); err != nil {
		return fmt.Errorf("clean interrupted journal writes: %w", err)
	}

	defer func() {
		if retErr != nil {
			_ = writeTransactionResult(resultPath, result{Status: "error", Action: string(action), Phase: string(journal.Phase), Error: retErr.Error()})
		}
	}()
	if err := validateTransactionFiles(journal, journalPath); err != nil {
		return err
	}
	if err := waitForParentV2(uint32(pid), readyPath); err != nil {
		return fmt.Errorf("wait for RouteWeaver process: %w", err)
	}

	if err := executeTransaction(&journal, journalPath); err != nil {
		return err
	}
	if err := writeTransactionResult(resultPath, result{Status: "success", Action: string(action), Phase: string(journal.Phase)}); err != nil {
		return err
	}
	// Cleanup is idempotent and separate from the committed transaction. If
	// interrupted or denied, keep the committed journal so a later invocation
	// can verify the pair and retry cleanup without repeating replacement.
	_ = cleanupCommittedTransaction(journal, journalPath)
	return nil
}

func waitForParentV2(pid uint32, readyPath string) error {
	handle, err := syscall.OpenProcess(0x00100000, false, pid)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(handle)
	if _, statErr := os.Lstat(readyPath); statErr == nil {
		if err := validateRegularFile(readyPath, false); err != nil {
			return fmt.Errorf("validate stale readiness marker: %w", err)
		}
		marker, err := os.ReadFile(readyPath)
		if err != nil {
			return err
		}
		if string(marker) != "ready" {
			return errors.New("stale readiness marker has unexpected contents")
		}
		if err := os.Remove(readyPath); err != nil {
			return fmt.Errorf("remove stale readiness marker: %w", err)
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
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
	result, err := syscall.WaitForSingleObject(handle, syscall.INFINITE)
	if err != nil {
		return err
	}
	if result != syscall.WAIT_OBJECT_0 {
		return fmt.Errorf("unexpected parent wait result %d", result)
	}
	return nil
}

func readTransactionJournal(path string) (transaction.Journal, error) {
	if err := validateRegularFile(path, false); err != nil {
		return transaction.Journal{}, fmt.Errorf("validate transaction journal: %w", err)
	}
	file, err := os.Open(path)
	if err != nil {
		return transaction.Journal{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 64<<10+1))
	if err != nil {
		return transaction.Journal{}, err
	}
	journal, err := transaction.DecodeJournal(data)
	if err != nil {
		return transaction.Journal{}, err
	}
	return journal, nil
}

func sameTransactionIdentity(a, b transaction.Journal) bool {
	return a.SchemaVersion == b.SchemaVersion &&
		a.ProtocolVersion == b.ProtocolVersion &&
		a.TransactionID == b.TransactionID &&
		a.Action == b.Action &&
		a.CreatedUTC.Equal(b.CreatedUTC) &&
		a.Paths == b.Paths &&
		a.SHA256 == b.SHA256
}

func validateTransactionDirectory(path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	current := filepath.Clean(absolute)
	for {
		info, err := os.Lstat(current)
		if err != nil {
			return fmt.Errorf("inspect directory %s: %w", current, err)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("path component %s is not a real directory", current)
		}
		if err := rejectReparsePoint(current); err != nil {
			return fmt.Errorf("path component %s is a reparse point: %w", current, err)
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return nil
}

func validateTransactionFiles(j transaction.Journal, journalPath string) error {
	manifestPath := j.Paths.CLIBackup + ".manifest.json"
	if err := ensureRollbackManifestForJournal(manifestPath, j); err != nil {
		return fmt.Errorf("validate durable rollback manifest: %w", err)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	self, err = filepath.Abs(self)
	if err != nil {
		return err
	}
	if self != j.Paths.HelperWorkerStage && self != j.Paths.HelperSelfCopy && self != j.Paths.HelperTarget {
		return errors.New("transaction worker must be the verified staged, copied, or installed v2 helper")
	}
	if err := validateRegularFile(self, false); err != nil {
		return fmt.Errorf("validate transaction worker: %w", err)
	}
	if err := rejectReparsePoint(journalPath); err != nil {
		return fmt.Errorf("journal must not be a reparse point: %w", err)
	}
	if err := validateRegularFile(j.Paths.CLITarget, false); err != nil {
		return fmt.Errorf("validate installed CLI: %w", err)
	}
	if _, statErr := os.Lstat(j.Paths.HelperTarget); statErr == nil {
		if err := validateRegularFile(j.Paths.HelperTarget, false); err != nil {
			return fmt.Errorf("validate installed helper: %w", err)
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	} else if j.Action == transaction.ActionInstall && j.SHA256.HelperPrevious != strings.Repeat("0", 64) {
		return errors.New("installed helper is missing but the journal does not authorize first-time helper installation")
	} else if j.Action == transaction.ActionRollback {
		absentHelperRollback := j.SHA256.HelperNew == strings.Repeat("0", 64) &&
			((j.Phase == transaction.PhaseFailedPairDurable && j.PendingOperation == "remove_helper") ||
				j.Phase == transaction.PhaseHelperRestored ||
				j.Phase == transaction.PhaseCLIRestored ||
				j.Phase == transaction.PhaseRollbackCommitted)
		if !absentHelperRollback {
			return errors.New("installed helper is missing outside a journaled legacy rollback removal")
		}
	}
	if j.Action == transaction.ActionRollback && j.SHA256.HelperNew == strings.Repeat("0", 64) &&
		(j.Phase == transaction.PhaseHelperRestored || j.Phase == transaction.PhaseCLIRestored || j.Phase == transaction.PhaseRollbackCommitted) {
		if _, err := os.Lstat(j.Paths.HelperTarget); err == nil {
			return errors.New("helper target must remain absent after legacy rollback removal")
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if err := verifyDigest(self, j.SHA256.HelperWorker); err != nil {
		return fmt.Errorf("transaction worker does not match the journal's verified helper image: %w", err)
	}
	for _, item := range []struct{ path, expected string }{
		{j.Paths.CLIStage, j.SHA256.CLINew},
		{j.Paths.HelperStage, j.SHA256.HelperNew},
		{j.Paths.HelperWorkerStage, j.SHA256.HelperWorker},
	} {
		if _, statErr := os.Lstat(item.path); statErr == nil {
			if err := validateRegularFile(item.path, false); err != nil {
				return fmt.Errorf("validate staged executable %s: %w", filepath.Base(item.path), err)
			}
			if err := verifyDigest(item.path, item.expected); err != nil {
				return err
			}
		} else if !os.IsNotExist(statErr) {
			return statErr
		}
	}
	if j.Action == transaction.ActionInstall && (j.Phase == transaction.PhaseBackupsDurable || j.Phase == transaction.PhaseHelperReplaced || j.Phase == transaction.PhaseCLIReplaced || j.Phase == transaction.PhaseCommitted) {
		if err := verifyDigest(j.Paths.CLIBackup, j.SHA256.CLIPrevious); err != nil {
			return fmt.Errorf("verify previous CLI backup: %w", err)
		}
		if j.SHA256.HelperPrevious != strings.Repeat("0", 64) {
			if err := verifyDigest(j.Paths.HelperBackup, j.SHA256.HelperPrevious); err != nil {
				return fmt.Errorf("verify previous helper backup: %w", err)
			}
		} else if _, err := os.Lstat(j.Paths.HelperBackup); !os.IsNotExist(err) {
			return errors.New("unexpected helper backup exists for first-time helper installation")
		}
	}
	if j.Action == transaction.ActionRollback && (j.Phase == transaction.PhaseFailedPairDurable || j.Phase == transaction.PhaseHelperRestored || j.Phase == transaction.PhaseCLIRestored || j.Phase == transaction.PhaseRollbackCommitted) {
		cleanupMayHaveStarted := j.Phase == transaction.PhaseRollbackCommitted
		if err := verifyTransactionFilePresence(j.Paths.CLIFailed, j.SHA256.CLIPrevious, "preserved failed CLI image", !cleanupMayHaveStarted); err != nil {
			return err
		}
		if err := verifyTransactionFilePresence(j.Paths.HelperFailed, j.SHA256.HelperPrevious, "preserved failed helper image", !cleanupMayHaveStarted); err != nil {
			return err
		}
	}
	return nil
}

func ensureRollbackManifestForJournal(path string, j transaction.Journal) error {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		// Backward compatibility: a CLI from the preceding paired-updater
		// release can create a protocol-v2 journal without the manifest. The
		// staged new helper may derive it from the already-validated journal,
		// but only before the first destructive operation.
		if j.Action != transaction.ActionInstall || j.Phase != transaction.PhasePrepared {
			return errors.New("required rollback manifest is missing outside a new prepared install")
		}
		manifest := transaction.RollbackManifest{
			SchemaVersion: transaction.RollbackManifestSchemaVersion,
			TransactionID: j.TransactionID,
			PreviousCLISHA256: j.SHA256.CLIPrevious,
			PreviousHelperSHA256: j.SHA256.HelperPrevious,
			InstalledCLISHA256: j.SHA256.CLINew,
			InstalledHelperSHA256: j.SHA256.HelperNew,
		}
		data, err := transaction.EncodeRollbackManifest(manifest)
		if err != nil { return err }
		if err := writeExclusiveFile(path, data); err != nil {
			return fmt.Errorf("create rollback manifest for a legacy CLI handoff: %w", err)
		}
	} else if err != nil {
		return err
	}
	required := !(j.Action == transaction.ActionRollback && j.Phase == transaction.PhaseRollbackCommitted)
	return validateRollbackManifestForJournal(path, j, required)
}

func validateRollbackManifestForJournal(path string, j transaction.Journal, required bool) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) { if required { return errors.New("required rollback manifest is missing") }; return nil }
	if err != nil { return err }
	if err := validateRegularFile(path, false); err != nil { return err }
	if info.Size() > 4<<10 { return errors.New("rollback manifest exceeds size limit") }
	data, err := os.ReadFile(path)
	if err != nil { return err }
	manifest, err := transaction.DecodeRollbackManifest(data)
	if err != nil { return err }
	if !manifest.MatchesJournal(j) { return errors.New("rollback manifest digests do not match the transaction journal") }
	return nil
}

func removeRollbackManifest(path string, j transaction.Journal) error {
	if err := validateRollbackManifestForJournal(path, j, false); err != nil { return err }
	if _, err := os.Lstat(path); os.IsNotExist(err) { return nil } else if err != nil { return err }
	if err := removeTransactionFile(path); err != nil && !os.IsNotExist(err) { return err }
	return nil
}

func verifyTransactionFilePresence(path, digest, label string, required bool) error {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		if required {
			return fmt.Errorf("%s is missing", label)
		}
		return nil
	} else if err != nil {
		return err
	}
	if err := verifyDigest(path, digest); err != nil {
		return fmt.Errorf("verify %s: %w", label, err)
	}
	return nil
}

func executeTransaction(j *transaction.Journal, journalPath string) error {
	if j.Phase == transaction.PhaseCommitted || j.Phase == transaction.PhaseRollbackCommitted {
		return verifyCommittedTransaction(*j)
	}
	if j.Phase == transaction.PhasePrepared || j.Phase == transaction.PhaseRollbackPrepared {
		var err error
		*j, err = j.Advance(transaction.PhaseParentExited)
		if err != nil {
			return err
		}
		if err := writeTransactionJournal(journalPath, *j); err != nil {
			return err
		}
	}
	if err := ensureHelperSelfCopy(j, journalPath); err != nil {
		return err
	}
	if j.Action == transaction.ActionInstall {
		return executeInstallTransaction(j, journalPath)
	}
	return executeRollbackTransaction(j, journalPath)
}

func ensureHelperSelfCopy(j *transaction.Journal, journalPath string) error {
	if j.Phase == transaction.PhaseParentExited {
		if _, err := os.Lstat(j.Paths.HelperSelfCopy); os.IsNotExist(err) {
			source := j.Paths.HelperWorkerStage
			if _, err := os.Lstat(source); os.IsNotExist(err) {
				source, err = os.Executable()
				if err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
			if err := copyExclusive(source, j.Paths.HelperSelfCopy); err != nil {
				return fmt.Errorf("preserve helper image for replacement: %w", err)
			}
		} else if err != nil {
			return err
		}
	}
	if _, err := os.Lstat(j.Paths.HelperSelfCopy); err == nil {
		if err := validateRegularFile(j.Paths.HelperSelfCopy, false); err != nil {
			return fmt.Errorf("validate helper self-copy: %w", err)
		}
		if err := verifyDigest(j.Paths.HelperSelfCopy, j.SHA256.HelperWorker); err != nil {
			return fmt.Errorf("verify helper self-copy: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if j.Action == transaction.ActionInstall && j.Phase == transaction.PhaseParentExited {
		var err error
		*j, err = j.Advance(transaction.PhaseHelperSelfCopyVerified)
		if err != nil {
			return err
		}
		return writeTransactionJournal(journalPath, *j)
	}
	return nil
}

func executeInstallTransaction(j *transaction.Journal, journalPath string) error {
	if j.Phase == transaction.PhaseHelperSelfCopyVerified {
		if err := ensureBackup(j.Paths.CLITarget, j.Paths.CLIBackup, j.SHA256.CLIPrevious); err != nil {
			return fmt.Errorf("preserve previous CLI: %w", err)
		}
		if j.SHA256.HelperPrevious != strings.Repeat("0", 64) {
			if err := ensureBackup(j.Paths.HelperTarget, j.Paths.HelperBackup, j.SHA256.HelperPrevious); err != nil {
				return fmt.Errorf("preserve previous helper: %w", err)
			}
		}
		var err error
		*j, err = j.Advance(transaction.PhaseBackupsDurable)
		if err != nil {
			return err
		}
		if err := writeTransactionJournal(journalPath, *j); err != nil {
			return err
		}
	}
	if j.Phase == transaction.PhaseBackupsDurable {
		if digestMatches(j.Paths.HelperTarget, j.SHA256.HelperNew) {
			j.PendingOperation = ""
			var err error
			*j, err = j.Advance(transaction.PhaseHelperReplaced)
			if err != nil {
				return err
			}
			if err := writeTransactionJournal(journalPath, *j); err != nil {
				return err
			}
		} else {
			if j.SHA256.HelperPrevious == strings.Repeat("0", 64) {
				if _, statErr := os.Lstat(j.Paths.HelperTarget); !os.IsNotExist(statErr) {
					return errors.New("unexpected helper target appeared during first-time helper installation")
				}
			} else if err := verifyDigest(j.Paths.HelperTarget, j.SHA256.HelperPrevious); err != nil {
				return fmt.Errorf("helper target is neither old nor new image: %w", err)
			}
			j.PendingOperation = "replace_helper"
			if err := writeTransactionJournal(journalPath, *j); err != nil {
				return err
			}
			if err := replaceVerified(j.Paths.HelperStage, j.Paths.HelperTarget, j.SHA256.HelperNew); err != nil {
				return fmt.Errorf("replace helper: %w", err)
			}
			j.PendingOperation = ""
			var err error
			*j, err = j.Advance(transaction.PhaseHelperReplaced)
			if err != nil {
				return err
			}
			if err := writeTransactionJournal(journalPath, *j); err != nil {
				return err
			}
		}
	}
	if j.Phase == transaction.PhaseHelperReplaced {
		if digestMatches(j.Paths.CLITarget, j.SHA256.CLINew) {
			j.PendingOperation = ""
			var err error
			*j, err = j.Advance(transaction.PhaseCLIReplaced)
			if err != nil {
				return err
			}
			if err := writeTransactionJournal(journalPath, *j); err != nil {
				return err
			}
		} else {
			if err := verifyDigest(j.Paths.CLITarget, j.SHA256.CLIPrevious); err != nil {
				return fmt.Errorf("CLI target is neither old nor new image: %w", err)
			}
			j.PendingOperation = "replace_cli"
			if err := writeTransactionJournal(journalPath, *j); err != nil {
				return err
			}
			if err := replaceVerified(j.Paths.CLIStage, j.Paths.CLITarget, j.SHA256.CLINew); err != nil {
				// The new helper and old CLI remain a journaled, recoverable pair;
				// the previous CLI/helper images are both durable in their backups.
				return fmt.Errorf("replace CLI: %w; transaction remains journaled for recovery", err)
			}
			j.PendingOperation = ""
			var err error
			*j, err = j.Advance(transaction.PhaseCLIReplaced)
			if err != nil {
				return err
			}
			if err := writeTransactionJournal(journalPath, *j); err != nil {
				return err
			}
		}
	}
	if j.Phase == transaction.PhaseCLIReplaced {
		if err := verifyCommittedPair(*j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
			return err
		}
		var err error
		*j, err = j.Advance(transaction.PhaseCommitted)
		if err != nil {
			return err
		}
		if err := writeTransactionJournal(journalPath, *j); err != nil {
			return err
		}
	}
	return verifyCommittedTransaction(*j)
}

func executeRollbackTransaction(j *transaction.Journal, journalPath string) error {
	if j.Phase == transaction.PhaseParentExited {
		if err := ensureBackup(j.Paths.CLITarget, j.Paths.CLIFailed, j.SHA256.CLIPrevious); err != nil {
			return fmt.Errorf("preserve current CLI for rollback: %w", err)
		}
		if err := ensureBackup(j.Paths.HelperTarget, j.Paths.HelperFailed, j.SHA256.HelperPrevious); err != nil {
			return fmt.Errorf("preserve current helper for rollback: %w", err)
		}
		var err error
		*j, err = j.Advance(transaction.PhaseFailedPairDurable)
		if err != nil {
			return err
		}
		if err := writeTransactionJournal(journalPath, *j); err != nil {
			return err
		}
	}
	if j.Phase == transaction.PhaseFailedPairDurable {
		if j.SHA256.HelperNew == strings.Repeat("0", 64) {
			if _, statErr := os.Lstat(j.Paths.HelperTarget); statErr == nil {
				if err := verifyDigest(j.Paths.HelperTarget, j.SHA256.HelperPrevious); err != nil {
					return fmt.Errorf("helper target is not the verified current image before legacy rollback: %w", err)
				}
				if j.PendingOperation == "" {
					j.PendingOperation = "remove_helper"
					if err := writeTransactionJournal(journalPath, *j); err != nil {
						return err
					}
				}
				if err := removeVerifiedTransactionFile(j.Paths.HelperTarget, j.SHA256.HelperPrevious, "current helper before legacy rollback", false); err != nil {
					return fmt.Errorf("remove helper for legacy rollback: %w", err)
				}
				afterTransactionHelperRemoval(*j)
			} else if os.IsNotExist(statErr) {
				if j.PendingOperation != "remove_helper" {
					return errors.New("helper disappeared before a durable legacy rollback removal intent")
				}
			} else {
				return statErr
			}
		} else if !digestMatches(j.Paths.HelperTarget, j.SHA256.HelperNew) {
			if err := verifyDigest(j.Paths.HelperTarget, j.SHA256.HelperPrevious); err != nil {
				return fmt.Errorf("helper target is neither current nor rollback image: %w", err)
			}
			j.PendingOperation = "restore_helper"
			if err := writeTransactionJournal(journalPath, *j); err != nil {
				return err
			}
			if err := replaceVerified(j.Paths.HelperStage, j.Paths.HelperTarget, j.SHA256.HelperNew); err != nil {
				return fmt.Errorf("restore previous helper: %w", err)
			}
		}
		j.PendingOperation = ""
		var err error
		*j, err = j.Advance(transaction.PhaseHelperRestored)
		if err != nil {
			return err
		}
		if err := writeTransactionJournal(journalPath, *j); err != nil {
			return err
		}
	}
	if j.Phase == transaction.PhaseHelperRestored {
		if !digestMatches(j.Paths.CLITarget, j.SHA256.CLINew) {
			if err := verifyDigest(j.Paths.CLITarget, j.SHA256.CLIPrevious); err != nil {
				return fmt.Errorf("CLI target is neither current nor rollback image: %w", err)
			}
			j.PendingOperation = "restore_cli"
			if err := writeTransactionJournal(journalPath, *j); err != nil {
				return err
			}
			if err := replaceVerified(j.Paths.CLIStage, j.Paths.CLITarget, j.SHA256.CLINew); err != nil {
				return fmt.Errorf("restore previous CLI: %w", err)
			}
		}
		j.PendingOperation = ""
		var err error
		*j, err = j.Advance(transaction.PhaseCLIRestored)
		if err != nil {
			return err
		}
		if err := writeTransactionJournal(journalPath, *j); err != nil {
			return err
		}
	}
	if j.Phase == transaction.PhaseCLIRestored {
		if err := verifyCommittedPair(*j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
			return err
		}
		var err error
		*j, err = j.Advance(transaction.PhaseRollbackCommitted)
		if err != nil {
			return err
		}
		if err := writeTransactionJournal(journalPath, *j); err != nil {
			return err
		}
	}
	return verifyCommittedTransaction(*j)
}

func verifyCommittedTransaction(j transaction.Journal) error {
	return verifyCommittedPair(j, j.SHA256.CLINew, j.SHA256.HelperNew)
}

func verifyCommittedPair(j transaction.Journal, cliDigest, helperDigest string) error {
	if err := verifyDigest(j.Paths.CLITarget, cliDigest); err != nil {
		return fmt.Errorf("verify installed CLI: %w", err)
	}
	if helperDigest == strings.Repeat("0", 64) {
		if _, err := os.Lstat(j.Paths.HelperTarget); err == nil {
			return errors.New("installed helper must be absent in the committed legacy installation")
		} else if !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := verifyDigest(j.Paths.HelperTarget, helperDigest); err != nil {
		return fmt.Errorf("verify installed helper: %w", err)
	}
	return nil
}

func cleanupCommittedTransaction(j transaction.Journal, journalPath string) error {
	// Keep the committed journal until every disposable transaction artifact
	// has either been removed or safely scheduled for deletion. This allows a
	// later invocation to retry cleanup without replaying the replacement.
	for _, item := range []struct{ path, digest, label string }{
		{j.Paths.CLIStage, j.SHA256.CLINew, "CLI staging file"},
		{j.Paths.HelperStage, j.SHA256.HelperNew, "helper staging file"},
		{j.Paths.HelperSelfCopy, j.SHA256.HelperWorker, "helper self-copy"},
		// Keep HelperWorkerStage until the journal is gone. It is the last
		// verified recovery executable if journal deletion is denied.
	} {
		if err := removeVerifiedTransactionFile(item.path, item.digest, item.label, true); err != nil {
			return err
		}
	}
	if j.Action == transaction.ActionRollback {
		if err := removeRollbackManifest(j.Paths.CLIBackup+".manifest.json", j); err != nil {
			return fmt.Errorf("remove committed rollback manifest: %w", err)
		}
		for _, item := range []struct{ path, digest, label string }{
			{j.Paths.CLIBackup, j.SHA256.CLINew, "rollback CLI backup"},
			{j.Paths.HelperBackup, j.SHA256.HelperNew, "rollback helper backup"},
			// These are durable snapshots of the failed pair. Once rollback is
			// committed and the restored pair has been verified, they are no
			// longer needed and must not accumulate beside the installation.
		} {
			if err := removeVerifiedTransactionFile(item.path, item.digest, item.label, false); err != nil {
				return err
			}
		}
	}
	if err := rejectReparsePoint(journalPath); err != nil {
		return err
	}
	if err := removeTransactionFile(journalPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove committed transaction journal: %w", err)
	}
	// The committed journal is now gone, so a leftover worker can only be an
	// orphaned temporary file, not the sole recovery path for a live journal.
	// If the running image is locked, use the deferred-delete fallback.
	if err := removeVerifiedTransactionFile(j.Paths.HelperWorkerStage, j.SHA256.HelperWorker, "helper worker staging file", true); err != nil {
		return err
	}
	return nil
}

func removeVerifiedTransactionFile(path, digest, label string, scheduleOnFailure bool) error {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := validateRegularFile(path, false); err != nil {
		return err
	}
	if err := verifyDigest(path, digest); err != nil {
		return fmt.Errorf("refuse to remove unverified %s: %w", label, err)
	}
	if err := removeTransactionFile(path); err != nil {
		if scheduleOnFailure {
			if scheduleErr := scheduleTransactionFileDeletion(path); scheduleErr == nil {
				return nil
			} else {
				return fmt.Errorf("remove %s: %v; schedule deletion at reboot: %w", label, err, scheduleErr)
			}
		}
		return fmt.Errorf("remove %s: %w", label, err)
	}
	return nil
}

func ensureBackup(source, destination, expectedDigest string) error {
	if _, err := os.Lstat(destination); err == nil {
		if err := validateRegularFile(destination, false); err != nil {
			return err
		}
		return verifyDigest(destination, expectedDigest)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := validateRegularFile(source, false); err != nil {
		return err
	}
	if err := copyExclusive(source, destination); err != nil {
		return err
	}
	return verifyDigest(destination, expectedDigest)
}

const (
	binaryReplaceAttempts = 20
	binaryReplaceRetryDelay = 250 * time.Millisecond
)

// replaceVerified retries only transient Windows image/file-lock failures.
// Security and path validation are repeated on every attempt; a changed target
// or staged payload fails closed rather than being overwritten.
func replaceVerified(source, target, expected string) error {
	if err := validateRegularFile(source, false); err != nil {
		return err
	}
	if err := verifyDigest(source, expected); err != nil {
		return err
	}

	targetExists := false
	targetDigest := ""
	if _, statErr := os.Lstat(target); statErr == nil {
		targetExists = true
		if err := rejectReparsePoint(target); err != nil {
			return err
		}
		if err := validateRegularFile(target, false); err != nil {
			return err
		}
		targetDigest, statErr = hashFile(target)
		if statErr != nil {
			return fmt.Errorf("hash existing replacement target: %w", statErr)
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}

	var replaceErr error
	for attempt := 0; attempt < binaryReplaceAttempts; attempt++ {
		if err := validateRegularFile(source, false); err != nil {
			return fmt.Errorf("revalidate staged replacement on attempt %d: %w", attempt+1, err)
		}
		if err := verifyDigest(source, expected); err != nil {
			return fmt.Errorf("reverify staged replacement on attempt %d: %w", attempt+1, err)
		}
		if targetExists {
			if err := verifyDigest(target, targetDigest); err != nil {
				if digestMatches(target, expected) {
					return nil
				}
				return fmt.Errorf("replacement target changed during retry: %w", err)
			}
		} else if _, err := os.Lstat(target); err == nil {
			if digestMatches(target, expected) {
				return nil
			}
			return errors.New("replacement target appeared during retry")
		} else if !os.IsNotExist(err) {
			return err
		}

		replaceErr = replaceTransactionBinaryFile(source, target)
		if replaceErr == nil {
			break
		}
		if !isTransientBinaryReplaceError(replaceErr) || attempt == binaryReplaceAttempts-1 {
			return replaceErr
		}
		// MoveFileExW can transiently return sharing/access errors while
		// Windows security software or another permitted reader closes an
		// image handle. Keep the durable transaction journal intact and retry.
		waitBeforeBinaryReplaceRetry(binaryReplaceRetryDelay)
	}
	if replaceErr != nil {
		return replaceErr
	}
	if err := validateRegularFile(target, false); err != nil {
		return err
	}
	return verifyDigest(target, expected)
}

func isTransientBinaryReplaceError(err error) bool {
	errno, ok := err.(syscall.Errno)
	if !ok {
		return false
	}
	return errno == syscall.ERROR_ACCESS_DENIED ||
		errno == syscall.Errno(32) || // ERROR_SHARING_VIOLATION
		errno == syscall.Errno(33) // ERROR_LOCK_VIOLATION
}

func verifyDigest(path, expected string) error {
	if err := validateRegularFile(path, false); err != nil {
		return err
	}
	got, err := hashFile(path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, expected) {
		return fmt.Errorf("SHA-256 mismatch for %s", filepath.Base(path))
	}
	return nil
}

func digestMatches(path, expected string) bool { return verifyDigest(path, expected) == nil }

// cleanupOrphanedJournalTemps removes only the exact random temporary names
// emitted by writeTransactionJournal. A process/power failure before the
// atomic replace may leave one behind; the authoritative journal remains the
// previous complete, validated file. Run only while holding the transaction
// lock so another helper cannot be writing the same transaction concurrently.
func cleanupOrphanedJournalTemps(journalPath string) error {
	dir := filepath.Dir(journalPath)
	prefix := filepath.Base(journalPath) + "."
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".tmp") {
			continue
		}
		nonce := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".tmp")
		if len(nonce) != 16 {
			continue
		}
		if _, err := hex.DecodeString(nonce); err != nil {
			continue
		}
		path := filepath.Join(dir, name)
		if err := validateRegularFile(path, false); err != nil {
			return fmt.Errorf("refuse unsafe interrupted journal temporary %s: %w", name, err)
		}
		if err := removeTransactionFile(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove interrupted journal temporary %s: %w", name, err)
		}
	}
	return nil
}

func writeTransactionJournal(path string, j transaction.Journal) error {
	if _, statErr := os.Lstat(path); statErr == nil {
		if err := validateRegularFile(path, false); err != nil {
			return err
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	data, err := transaction.EncodeJournal(j)
	if err != nil {
		return err
	}
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	temp := path + "." + hex.EncodeToString(nonce[:]) + ".tmp"
	if err := writeJournalTemporaryFile(temp, data); err != nil {
		return err
	}
	if err := replaceTransactionJournalFile(temp, path); err != nil {
		_ = os.Remove(temp)
		return err
	}
	verified, err := readTransactionJournal(path)
	if err != nil {
		return fmt.Errorf("re-open replaced transaction journal: %w", err)
	}
	if verified.TransactionID != j.TransactionID || verified.Phase != j.Phase || verified.PendingOperation != j.PendingOperation {
		return errors.New("replaced transaction journal does not match the requested state")
	}
	afterTransactionJournalWrite(verified)
	return nil
}

func writeTransactionResult(path string, value result) error {
	if _, statErr := os.Lstat(path); statErr == nil {
		if err := validateRegularFile(path, false); err != nil {
			return err
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if existing, readErr := os.ReadFile(path); readErr == nil {
		var current result
		if json.Unmarshal(existing, &current) == nil && current.Status == value.Status && current.Action == value.Action && current.Phase == value.Phase {
			return nil
		}
		var nonce [8]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return err
		}
		temp := path + "." + hex.EncodeToString(nonce[:]) + ".tmp"
		if err := writeExclusiveFile(temp, data); err != nil {
			return err
		}
		if err := moveFileReplaceWriteThrough(temp, path); err != nil {
			return err
		}
	} else if !os.IsNotExist(readErr) {
		return readErr
	} else if err := writeExclusiveFile(path, data); err != nil {
		return err
	}
	verifiedData, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var verified result
	if err := json.Unmarshal(verifiedData, &verified); err != nil {
		return err
	}
	if verified.Status != value.Status || verified.Action != value.Action || verified.Phase != value.Phase {
		return errors.New("terminal result verification failed")
	}
	return nil
}

func writeExclusiveFile(path string, data []byte) error {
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
	ok = true
	return nil
}

func scheduleDeleteAfterReboot(path string) error {
	from, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	r1, _, callErr := moveFileExProc.Call(uintptr(unsafe.Pointer(from)), 0, moveFileDelayUntilReboot)
	if r1 == 0 {
		if callErr != syscall.Errno(0) {
			return callErr
		}
		return errors.New("MoveFileExW could not schedule deletion at reboot")
	}
	return nil
}

func moveFileReplaceWriteThrough(source, target string) error {
	from, err := syscall.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	r1, _, callErr := moveFileExProc.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), moveFileReplaceExisting|moveFileWriteThrough)
	if r1 == 0 {
		if callErr != syscall.Errno(0) {
			return callErr
		}
		return errors.New("MoveFileExW failed")
	}
	return nil
}

func acquireTransactionLock(path string) (*transactionLock, error) {
	if _, err := os.Lstat(path); err == nil {
		if err := rejectReparsePoint(path); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := rejectReparsePoint(path); err != nil {
		_ = file.Close()
		return nil, err
	}
	lock := &transactionLock{file: file}
	r1, _, callErr := lockFileExProc.Call(file.Fd(), lockFileExclusive|lockFileFailImmediately, 0, 1, 0, uintptr(unsafe.Pointer(&lock.overlapped)))
	if r1 == 0 {
		_ = file.Close()
		if callErr != syscall.Errno(0) {
			return nil, callErr
		}
		return nil, errors.New("transaction lock is held")
	}
	return lock, nil
}

func (l *transactionLock) release() {
	if l == nil || l.file == nil {
		return
	}
	_, _, _ = unlockFileExProc.Call(l.file.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&l.overlapped)))
	_ = l.file.Close()
}
