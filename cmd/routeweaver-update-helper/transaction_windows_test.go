//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/updater/transaction"
)

func transactionFixture(t *testing.T, action transaction.Action, phase transaction.Phase) (transaction.Journal, string) {
	t.Helper()
	dir := t.TempDir()
	id := strings.Repeat("b", 32)
	path := func(name string) string { return filepath.Join(dir, name) }
	j := transaction.Journal{
		SchemaVersion:   transaction.JournalSchemaVersion,
		ProtocolVersion: transaction.JournalProtocolVersion,
		TransactionID:   id,
		Action:          action,
		Phase:           phase,
		CreatedUTC:      time.Now().UTC(),
		Paths: transaction.Paths{
			CLITarget:         path("routeweaver.exe"),
			HelperTarget:      path("routeweaver-update-helper.exe"),
			CLIStage:          path(".routeweaver-update-" + id + "-cli.stage.exe"),
			HelperStage:       path(".routeweaver-update-" + id + "-helper.stage.exe"),
			HelperWorkerStage: path(".routeweaver-update-" + id + "-helper-worker.stage.exe"),
			HelperSelfCopy:    path(".routeweaver-update-" + id + "-helper.self.exe"),
			CLIBackup:         path("routeweaver.exe.previous"),
			HelperBackup:      path("routeweaver-update-helper.exe.previous"),
			CLIFailed:         path("routeweaver-failed-" + id + ".exe"),
			HelperFailed:      path("routeweaver-update-helper-failed-" + id + ".exe"),
		},
		SHA256: transaction.Digests{
			CLINew:         digestTestBytes([]byte("new-cli")),
			HelperNew:      digestTestBytes([]byte("new-helper")),
			HelperWorker:   digestTestBytes([]byte("new-helper")),
			CLIPrevious:    digestTestBytes([]byte("old-cli")),
			HelperPrevious: digestTestBytes([]byte("old-helper")),
		},
	}
	if action == transaction.ActionRollback {
        j.SHA256.HelperWorker = digestTestBytes([]byte("old-helper"))
    }
    journalPath := path("routeweaver.exe.update-transaction.json")
	data, err := transaction.EncodeJournal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journalPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return j, journalPath
}

func writeTransactionFixtureFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func digestTestBytes(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func TestInstallRecoveryRecognizesHelperReplacementBeforeJournalAdvance(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionInstall, transaction.PhaseBackupsDurable)
	j.PendingOperation = "replace_helper"
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIStage, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperWorkerStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIBackup, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperBackup, []byte("old-helper"))
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatal(err)
	}

	if err := executeInstallTransaction(&j, journalPath); err != nil {
		t.Fatalf("recover install: %v", err)
	}
	if err := verifyCommittedPair(j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
		t.Fatal(err)
	}
	if j.Phase != transaction.PhaseCommitted {
		t.Fatalf("phase = %q", j.Phase)
	}
}

func TestInstallRecoveryRecognizesCLIReplacementBeforeJournalAdvance(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionInstall, transaction.PhaseHelperReplaced)
	j.PendingOperation = "replace_cli"
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperWorkerStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIBackup, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperBackup, []byte("old-helper"))
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatal(err)
	}

	if err := executeInstallTransaction(&j, journalPath); err != nil {
		t.Fatalf("recover install: %v", err)
	}
	if err := verifyCommittedPair(j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
		t.Fatal(err)
	}
	if j.Phase != transaction.PhaseCommitted {
		t.Fatalf("phase = %q", j.Phase)
	}
}

func TestRollbackRunsCurrentV2WorkerAndRestoresLegacyHelperPayload(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionRollback, transaction.PhaseFailedPairDurable)
	j.SHA256.CLINew, j.SHA256.CLIPrevious = j.SHA256.CLIPrevious, j.SHA256.CLINew
	j.SHA256.HelperNew, j.SHA256.HelperPrevious = j.SHA256.HelperPrevious, j.SHA256.HelperNew
    j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIStage, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperStage, []byte("old-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperWorkerStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIBackup, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperBackup, []byte("old-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIFailed, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperFailed, []byte("new-helper"))
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatal(err)
	}

	if err := executeRollbackTransaction(&j, journalPath); err != nil {
		t.Fatalf("execute paired rollback: %v", err)
	}
	if err := verifyCommittedPair(j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
		t.Fatal(err)
	}
	if j.Phase != transaction.PhaseRollbackCommitted {
		t.Fatalf("phase = %q", j.Phase)
	}
}

func TestRollbackRecoveryRecognizesHelperRestoreBeforeJournalAdvance(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionRollback, transaction.PhaseFailedPairDurable)
	j.SHA256.CLINew, j.SHA256.CLIPrevious = j.SHA256.CLIPrevious, j.SHA256.CLINew
	j.SHA256.HelperNew, j.SHA256.HelperPrevious = j.SHA256.HelperPrevious, j.SHA256.HelperNew
    j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	j.PendingOperation = "restore_helper"
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("old-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIStage, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperStage, []byte("old-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperWorkerStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIBackup, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperBackup, []byte("old-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIFailed, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperFailed, []byte("new-helper"))
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatal(err)
	}

	if err := executeRollbackTransaction(&j, journalPath); err != nil {
		t.Fatalf("recover rollback: %v", err)
	}
	if err := verifyCommittedPair(j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
		t.Fatal(err)
	}
	if j.Phase != transaction.PhaseRollbackCommitted {
		t.Fatalf("phase = %q", j.Phase)
	}
}

func TestInstallRecoveryCompletesPartiallyDurableBackups(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionInstall, transaction.PhaseHelperSelfCopyVerified)
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("old-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIStage, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperWorkerStage, []byte("new-helper"))
	// Simulate power loss after the first backup was made but before the
	// second backup and the durable phase transition.
	writeTransactionFixtureFile(t, j.Paths.CLIBackup, []byte("old-cli"))
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatal(err)
	}

	if err := executeInstallTransaction(&j, journalPath); err != nil {
		t.Fatalf("resume partially backed-up install: %v", err)
	}
	if j.Phase != transaction.PhaseCommitted {
		t.Fatalf("phase = %q, want committed", j.Phase)
	}
	if err := verifyCommittedPair(j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
		t.Fatal(err)
	}
	if err := verifyDigest(j.Paths.CLIBackup, j.SHA256.CLIPrevious); err != nil {
		t.Fatalf("preserved CLI backup: %v", err)
	}
	if err := verifyDigest(j.Paths.HelperBackup, j.SHA256.HelperPrevious); err != nil {
		t.Fatalf("preserved helper backup: %v", err)
	}
}

func TestRollbackRecoveryRecognizesCLIRestoreBeforeJournalAdvance(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionRollback, transaction.PhaseHelperRestored)
	j.SHA256.CLINew, j.SHA256.CLIPrevious = j.SHA256.CLIPrevious, j.SHA256.CLINew
	j.SHA256.HelperNew, j.SHA256.HelperPrevious = j.SHA256.HelperPrevious, j.SHA256.HelperNew
    j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	j.PendingOperation = "restore_cli"
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("old-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIStage, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperStage, []byte("old-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperWorkerStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIFailed, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperFailed, []byte("new-helper"))
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatal(err)
	}

	if err := executeRollbackTransaction(&j, journalPath); err != nil {
		t.Fatalf("recover rollback after CLI restore: %v", err)
	}
	if j.Phase != transaction.PhaseRollbackCommitted {
		t.Fatalf("phase = %q, want rollback committed", j.Phase)
	}
	if err := verifyCommittedPair(j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
		t.Fatal(err)
	}
}

func TestValidateTransactionDirectoryAcceptsOrdinaryDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := validateTransactionDirectory(dir); err != nil {
		t.Fatalf("ordinary directory should be accepted: %v", err)
	}
}

func TestRunTransactionV2ValidatesJournalDirectoryBeforeReading(t *testing.T) {
	root := t.TempDir()
	realParent := filepath.Join(root, "real-parent")
	if err := os.Mkdir(realParent, 0o700); err != nil {
		t.Fatal(err)
	}
	installDir := filepath.Join(realParent, "install")
	if err := os.Mkdir(installDir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked-parent")
	if err := os.Symlink(realParent, link); err != nil {
		t.Skipf("creating a Windows directory symlink requires privileges or Developer Mode: %v", err)
	}

	journal := filepath.Join(link, "install", "routeweaver.exe.update-transaction.json")
	result := filepath.Join(link, "install", "routeweaver.exe.update-result.json")
	ready := filepath.Join(link, "install", "routeweaver.exe.update-ready")
	err := runTransactionV2([]string{"install", "1", journal, result, ready})
	if err == nil || !strings.Contains(err.Error(), "validate journal directory before reading") {
		t.Fatalf("helper must validate journal directory before opening the journal, got: %v", err)
	}
}

func TestValidateTransactionDirectoryRejectsReparsePoint(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "linked-install")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("creating a Windows directory symlink requires privileges or Developer Mode: %v", err)
	}
	if err := validateTransactionDirectory(link); err == nil {
		t.Fatal("expected a reparse-point installation directory to be rejected")
	}
}

func TestSameTransactionIdentityAllowsPhaseAdvanceOnly(t *testing.T) {
	before, _ := transactionFixture(t, transaction.ActionInstall, transaction.PhasePrepared)
	after := before
	after.Phase = transaction.PhaseParentExited
	if !sameTransactionIdentity(before, after) {
		t.Fatal("phase advancement must preserve transaction identity")
	}
	after.SHA256.CLINew = strings.Repeat("f", 64)
	if sameTransactionIdentity(before, after) {
		t.Fatal("digest mutation must change transaction identity")
	}
}

func TestRollbackCleanupRemovesVerifiedFailedPairSnapshots(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionRollback, transaction.PhaseRollbackCommitted)
	j.SHA256.CLINew, j.SHA256.CLIPrevious = j.SHA256.CLIPrevious, j.SHA256.CLINew
	j.SHA256.HelperNew, j.SHA256.HelperPrevious = j.SHA256.HelperPrevious, j.SHA256.HelperNew
    j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("old-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIFailed, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperFailed, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIBackup, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperBackup, []byte("old-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIStage, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperStage, []byte("old-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperWorkerStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperSelfCopy, []byte("new-helper"))
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatal(err)
	}

	if err := cleanupCommittedTransaction(j, journalPath); err != nil {
		t.Fatalf("cleanup committed rollback: %v", err)
	}
	for _, path := range []string{j.Paths.CLIBackup, j.Paths.HelperBackup, j.Paths.CLIStage, j.Paths.HelperStage, j.Paths.HelperWorkerStage, j.Paths.HelperSelfCopy, journalPath} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("transaction artifact %q remains (err=%v)", filepath.Base(path), err)
		}
	}
	for _, item := range []struct{ path, digest string }{
		{j.Paths.CLIFailed, j.SHA256.CLIPrevious},
		{j.Paths.HelperFailed, j.SHA256.HelperPrevious},
	} {
		if err := verifyDigest(item.path, item.digest); err != nil {
			t.Errorf("failed rollback snapshot was not retained and verified: %v", err)
		}
	}
if err := verifyCommittedPair(j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
		t.Fatalf("cleanup changed restored pair: %v", err)
	}
}

func TestVerifyTransactionFilePresenceAllowsMissingOnlyAfterCommit(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "already-cleaned.exe")
	if err := verifyTransactionFilePresence(missing, digestTestBytes([]byte("image")), "failed image", false); err != nil {
		t.Fatalf("committed cleanup retry should allow an already removed file: %v", err)
	}
	if err := verifyTransactionFilePresence(missing, digestTestBytes([]byte("image")), "failed image", true); err == nil {
		t.Fatal("pre-commit validation must reject a missing failed-image snapshot")
	}
	writeTransactionFixtureFile(t, missing, []byte("tampered"))
	if err := verifyTransactionFilePresence(missing, digestTestBytes([]byte("image")), "failed image", false); err == nil {
		t.Fatal("cleanup retry must still reject a present but tampered snapshot")
	}
}

func TestCleanupOrphanedJournalTempsRemovesOnlyExactAtomicWriteTemps(t *testing.T) {
	dir := t.TempDir()
	journal := filepath.Join(dir, "routeweaver.exe.update-transaction.json")
	validTemp := journal + ".0123456789abcdef.tmp"
	unrelated := journal + ".not-a-nonce.tmp"
	wrongSuffix := journal + ".0123456789abcdef.bak"
	for _, path := range []string{validTemp, unrelated, wrongSuffix} {
		writeTransactionFixtureFile(t, path, []byte("partial journal bytes"))
	}
	if err := cleanupOrphanedJournalTemps(journal); err != nil {
		t.Fatalf("cleanup interrupted journal write: %v", err)
	}
	if _, err := os.Lstat(validTemp); !os.IsNotExist(err) {
		t.Fatalf("exact interrupted temp remains: %v", err)
	}
	for _, path := range []string{unrelated, wrongSuffix} {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("unrelated file was changed: %s (%v)", filepath.Base(path), err)
		}
	}
}

func TestTransactionLockRejectsConcurrentHelperAndReleases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "routeweaver.exe.update-lock")
	first, err := acquireTransactionLock(path)
	if err != nil {
		t.Fatalf("acquire first lock: %v", err)
	}
	if second, err := acquireTransactionLock(path); err == nil {
		second.release()
		t.Fatal("second helper acquired a lock held by the first helper")
	}
	first.release()
	third, err := acquireTransactionLock(path)
	if err != nil {
		t.Fatalf("lock was not released after helper exit: %v", err)
	}
	third.release()
}

func TestCleanupRetainsRecoveryWorkerWhenJournalRemovalFails(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionInstall, transaction.PhaseCommitted)
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIStage, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperWorkerStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperSelfCopy, []byte("new-helper"))
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatal(err)
	}

	originalRemove, originalSchedule := removeTransactionFile, scheduleTransactionFileDeletion
	t.Cleanup(func() { removeTransactionFile, scheduleTransactionFileDeletion = originalRemove, originalSchedule })
	removeTransactionFile = func(path string) error {
		if path == journalPath {
			return syscall.ERROR_ACCESS_DENIED
		}
		return originalRemove(path)
	}
	scheduleTransactionFileDeletion = func(string) error { return syscall.ERROR_ACCESS_DENIED }

	if err := cleanupCommittedTransaction(j, journalPath); err == nil {
		t.Fatal("cleanup must report a journal deletion failure")
	}
	if _, err := os.Lstat(journalPath); err != nil {
		t.Fatalf("committed journal must remain available for retry: %v", err)
	}
	if err := verifyDigest(j.Paths.HelperWorkerStage, j.SHA256.HelperWorker); err != nil {
		t.Fatalf("verified recovery worker must remain while the journal exists: %v", err)
	}
}

func TestCleanupKeepsJournalWhenTemporaryFileCannotBeRemovedOrScheduled(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionInstall, transaction.PhaseCommitted)
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIStage, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperWorkerStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperSelfCopy, []byte("new-helper"))
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatal(err)
	}
	originalRemove, originalSchedule := removeTransactionFile, scheduleTransactionFileDeletion
	t.Cleanup(func() { removeTransactionFile, scheduleTransactionFileDeletion = originalRemove, originalSchedule })
	removeTransactionFile = func(string) error { return syscall.ERROR_ACCESS_DENIED }
	scheduleTransactionFileDeletion = func(string) error { return syscall.ERROR_ACCESS_DENIED }
	if err := cleanupCommittedTransaction(j, journalPath); err == nil {
		t.Fatal("cleanup must report failure when deletion and reboot scheduling both fail")
	}
	if _, err := os.Lstat(journalPath); err != nil {
		t.Fatalf("committed journal must remain available for retry: %v", err)
	}
}

func TestCleanupSchedulesLockedTemporaryFileAndRetainsJournalUntilDone(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionInstall, transaction.PhaseCommitted)
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIStage, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperWorkerStage, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.HelperSelfCopy, []byte("new-helper"))
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatal(err)
	}
	originalRemove, originalSchedule := removeTransactionFile, scheduleTransactionFileDeletion
	t.Cleanup(func() { removeTransactionFile, scheduleTransactionFileDeletion = originalRemove, originalSchedule })
	var scheduled []string
	removeTransactionFile = func(path string) error {
		if path == j.Paths.HelperSelfCopy {
			return syscall.ERROR_ACCESS_DENIED
		}
		return originalRemove(path)
	}
	scheduleTransactionFileDeletion = func(path string) error { scheduled = append(scheduled, path); return nil }
	if err := cleanupCommittedTransaction(j, journalPath); err != nil {
		t.Fatalf("cleanup with reboot-scheduled self-copy: %v", err)
	}
	if len(scheduled) != 1 || scheduled[0] != j.Paths.HelperSelfCopy {
		t.Fatalf("unexpected scheduled deletions: %v", scheduled)
	}
	if _, err := os.Lstat(journalPath); !os.IsNotExist(err) {
		t.Fatalf("journal should be removed after all cleanup actions are complete: %v", err)
	}
}

func TestInstallRecoveryAfterCLIDurableReplacementCommitsVerifiedPair(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionInstall, transaction.PhaseCLIReplaced)
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIBackup, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperBackup, []byte("old-helper"))
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatal(err)
	}
	if err := executeInstallTransaction(&j, journalPath); err != nil {
		t.Fatalf("resume after CLI replacement: %v", err)
	}
	if j.Phase != transaction.PhaseCommitted {
		t.Fatalf("phase = %q, want committed", j.Phase)
	}
	if err := verifyCommittedPair(j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
		t.Fatal(err)
	}
}

func TestRollbackRecoveryAfterCLIDurableRestoreCommitsVerifiedPair(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionRollback, transaction.PhaseCLIRestored)
	j.SHA256.CLINew, j.SHA256.CLIPrevious = j.SHA256.CLIPrevious, j.SHA256.CLINew
	j.SHA256.HelperNew, j.SHA256.HelperPrevious = j.SHA256.HelperPrevious, j.SHA256.HelperNew
    j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("old-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("old-helper"))
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatal(err)
	}
	if err := executeRollbackTransaction(&j, journalPath); err != nil {
		t.Fatalf("resume after CLI restore: %v", err)
	}
	if j.Phase != transaction.PhaseRollbackCommitted {
		t.Fatalf("phase = %q, want rollback committed", j.Phase)
	}
	if err := verifyCommittedPair(j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
		t.Fatal(err)
	}
}

func TestRollbackRecoveryMatrixIsIdempotentAcrossDurablePhases(t *testing.T) {
	phases := []struct {
		name       transaction.Phase
		helperData []byte
		cliData    []byte
	}{
		{name: transaction.PhaseFailedPairDurable, helperData: []byte("new-helper"), cliData: []byte("new-cli")},
		{name: transaction.PhaseHelperRestored, helperData: []byte("old-helper"), cliData: []byte("new-cli")},
		{name: transaction.PhaseCLIRestored, helperData: []byte("old-helper"), cliData: []byte("old-cli")},
		{name: transaction.PhaseRollbackCommitted, helperData: []byte("old-helper"), cliData: []byte("old-cli")},
	}

	for _, tc := range phases {
		t.Run(string(tc.name), func(t *testing.T) {
			j, journalPath := transactionFixture(t, transaction.ActionRollback, tc.name)
			// Rollback swaps the journal's new/previous identities: the
			// previous images are the desired committed pair, while the
			// current images are retained as failed snapshots.
			j.SHA256.CLINew, j.SHA256.CLIPrevious = j.SHA256.CLIPrevious, j.SHA256.CLINew
			j.SHA256.HelperNew, j.SHA256.HelperPrevious = j.SHA256.HelperPrevious, j.SHA256.HelperNew
    j.SHA256.HelperWorker = j.SHA256.HelperPrevious
			j.SHA256.HelperWorker = j.SHA256.HelperPrevious

			writeTransactionFixtureFile(t, j.Paths.CLITarget, tc.cliData)
			writeTransactionFixtureFile(t, j.Paths.HelperTarget, tc.helperData)
			writeTransactionFixtureFile(t, j.Paths.CLIFailed, []byte("new-cli"))
			writeTransactionFixtureFile(t, j.Paths.HelperFailed, []byte("new-helper"))
			if tc.name == transaction.PhaseFailedPairDurable || tc.name == transaction.PhaseHelperRestored {
				writeTransactionFixtureFile(t, j.Paths.CLIStage, []byte("old-cli"))
			}
			if tc.name == transaction.PhaseFailedPairDurable {
				writeTransactionFixtureFile(t, j.Paths.HelperStage, []byte("old-helper"))
			}
			if err := writeTransactionJournal(journalPath, j); err != nil {
				t.Fatal(err)
			}

			if err := executeRollbackTransaction(&j, journalPath); err != nil {
				t.Fatalf("recover rollback from %s: %v", tc.name, err)
			}
			if j.Phase != transaction.PhaseRollbackCommitted {
				t.Fatalf("phase = %q, want %q", j.Phase, transaction.PhaseRollbackCommitted)
			}
			if err := verifyCommittedPair(j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
				t.Fatalf("restored pair verification: %v", err)
			}
			if err := verifyDigest(j.Paths.CLIFailed, digestTestBytes([]byte("new-cli"))); err != nil {
				t.Fatalf("failed CLI snapshot was not preserved: %v", err)
			}
			if err := verifyDigest(j.Paths.HelperFailed, digestTestBytes([]byte("new-helper"))); err != nil {
				t.Fatalf("failed helper snapshot was not preserved: %v", err)
			}

			// A delayed/retried worker must verify the committed pair and
			// must not perform another replacement or alter failed snapshots.
			if err := executeRollbackTransaction(&j, journalPath); err != nil {
				t.Fatalf("repeat committed rollback: %v", err)
			}
			if err := verifyCommittedPair(j, j.SHA256.CLINew, j.SHA256.HelperNew); err != nil {
				t.Fatalf("pair changed after repeated rollback: %v", err)
			}
			if err := verifyDigest(j.Paths.CLIFailed, digestTestBytes([]byte("new-cli"))); err != nil {
				t.Fatalf("failed CLI snapshot changed after repeated rollback: %v", err)
			}
			if err := verifyDigest(j.Paths.HelperFailed, digestTestBytes([]byte("new-helper"))); err != nil {
				t.Fatalf("failed helper snapshot changed after repeated rollback: %v", err)
			}
		})
	}
}

func legacyRollbackFixture(t *testing.T, phase transaction.Phase, pending string, helperPresent bool) (transaction.Journal, string) {
	t.Helper()
	j, journalPath := transactionFixture(t, transaction.ActionRollback, phase)
	j.SHA256.CLINew, j.SHA256.CLIPrevious = j.SHA256.CLIPrevious, j.SHA256.CLINew
	j.SHA256.HelperNew = strings.Repeat("0", 64)
	j.SHA256.HelperPrevious = digestTestBytes([]byte("new-helper"))
	j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	j.PendingOperation = pending
	writeTransactionFixtureFile(t, j.Paths.CLITarget, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.CLIFailed, []byte("new-cli"))
	writeTransactionFixtureFile(t, j.Paths.HelperFailed, []byte("new-helper"))
	writeTransactionFixtureFile(t, j.Paths.CLIStage, []byte("old-cli"))
	if helperPresent {
		writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("new-helper"))
	}
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatalf("write legacy rollback journal: %v", err)
	}
	return j, journalPath
}

func TestEnsureRollbackManifestCreatesForLegacyCLIProtocolV2Handoff(t *testing.T) {
	j, _ := transactionFixture(t, transaction.ActionInstall, transaction.PhasePrepared)
	path := j.Paths.CLIBackup + ".manifest.json"
	if err := ensureRollbackManifestForJournal(path, j); err != nil { t.Fatalf("legacy CLI prepared journal should receive a manifest: %v", err) }
	if err := validateRollbackManifestForJournal(path, j, true); err != nil { t.Fatalf("created manifest does not match journal: %v", err) }
	j.Phase = transaction.PhaseBackupsDurable
	if err := os.Remove(path); err != nil { t.Fatal(err) }
	if err := ensureRollbackManifestForJournal(path, j); err == nil { t.Fatal("missing manifest after the prepared phase must fail closed") }
}

func TestValidateRollbackManifestForJournalBindsBothPreviousAndInstalledImages(t *testing.T) {
	j, _ := transactionFixture(t, transaction.ActionInstall, transaction.PhasePrepared)
	manifest := transaction.RollbackManifest{SchemaVersion: transaction.RollbackManifestSchemaVersion, TransactionID: j.TransactionID, PreviousCLISHA256: j.SHA256.CLIPrevious, PreviousHelperSHA256: j.SHA256.HelperPrevious, InstalledCLISHA256: j.SHA256.CLINew, InstalledHelperSHA256: j.SHA256.HelperNew}
	data, err := transaction.EncodeRollbackManifest(manifest)
	if err != nil { t.Fatal(err) }
	path := j.Paths.CLIBackup + ".manifest.json"
	if err := os.WriteFile(path, data, 0o600); err != nil { t.Fatal(err) }
	if err := validateRollbackManifestForJournal(path, j, true); err != nil { t.Fatalf("matching manifest rejected: %v", err) }
	j.SHA256.HelperPrevious = digestTestBytes([]byte("tampered-helper"))
	if err := validateRollbackManifestForJournal(path, j, true); err == nil { t.Fatal("manifest with mismatched helper digest must be rejected") }
}

func TestRollbackRestoresLegacyCLIOnlyInstallation(t *testing.T) {
	j, journalPath := legacyRollbackFixture(t, transaction.PhaseFailedPairDurable, "", true)
	if err := executeRollbackTransaction(&j, journalPath); err != nil {
		t.Fatalf("rollback to legacy CLI-only installation: %v", err)
	}
	if j.Phase != transaction.PhaseRollbackCommitted {
		t.Fatalf("phase = %q, want rollback committed", j.Phase)
	}
	if err := verifyCommittedTransaction(j); err != nil {
		t.Fatalf("verify restored legacy installation: %v", err)
	}
	if data, err := os.ReadFile(j.Paths.CLITarget); err != nil || string(data) != "old-cli" {
		t.Fatalf("restored CLI = %q, err=%v", data, err)
	}
	if _, err := os.Lstat(j.Paths.HelperTarget); !os.IsNotExist(err) {
		t.Fatalf("helper target should be absent after rollback, err=%v", err)
	}
	if err := verifyDigest(j.Paths.HelperFailed, digestTestBytes([]byte("new-helper"))); err != nil {
		t.Fatalf("current helper recovery snapshot was not preserved: %v", err)
	}
	if err := executeRollbackTransaction(&j, journalPath); err != nil {
		t.Fatalf("repeat committed legacy rollback: %v", err)
	}
}

func TestRollbackRecoversAfterLegacyHelperRemovalBeforePhaseAdvance(t *testing.T) {
	j, journalPath := legacyRollbackFixture(t, transaction.PhaseFailedPairDurable, "remove_helper", false)
	if err := executeRollbackTransaction(&j, journalPath); err != nil {
		t.Fatalf("recover legacy rollback after helper removal: %v", err)
	}
	if j.Phase != transaction.PhaseRollbackCommitted {
		t.Fatalf("phase = %q, want rollback committed", j.Phase)
	}
	if err := verifyCommittedTransaction(j); err != nil {
		t.Fatalf("verify recovered legacy installation: %v", err)
	}
}

func TestRollbackRefusesUnexpectedHelperDuringLegacyRemoval(t *testing.T) {
	j, journalPath := legacyRollbackFixture(t, transaction.PhaseFailedPairDurable, "", true)
	writeTransactionFixtureFile(t, j.Paths.HelperTarget, []byte("unexpected-helper"))
	if err := executeRollbackTransaction(&j, journalPath); err == nil {
		t.Fatal("expected unexpected helper digest to be rejected")
	}
	if data, err := os.ReadFile(j.Paths.HelperTarget); err != nil || string(data) != "unexpected-helper" {
		t.Fatalf("unexpected helper was modified: data=%q err=%v", data, err)
	}
}

func TestWriteTransactionJournalRepeatedReplacementKeepsOneValidJournal(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionInstall, transaction.PhasePrepared)
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatalf("initial journal write: %v", err)
	}
	j.Phase = transaction.PhaseParentExited
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatalf("second journal write: %v", err)
	}
	j.Phase = transaction.PhaseHelperSelfCopyVerified
	if err := writeTransactionJournal(journalPath, j); err != nil {
		t.Fatalf("third journal write: %v", err)
	}
	got, err := readTransactionJournal(journalPath)
	if err != nil {
		t.Fatalf("read final journal: %v", err)
	}
	if got.TransactionID != j.TransactionID || got.Phase != j.Phase {
		t.Fatalf("final journal identity/phase = %s/%s, want %s/%s", got.TransactionID, got.Phase, j.TransactionID, j.Phase)
	}
	entries, err := os.ReadDir(filepath.Dir(journalPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), filepath.Base(journalPath)+".") && strings.HasSuffix(entry.Name(), ".tmp") {
			t.Errorf("successful replacement left temporary journal file %q", entry.Name())
		}
	}
}

func TestWriteTransactionJournalReplaceFailurePreservesPreviousJournal(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionInstall, transaction.PhasePrepared)
	original, err := readTransactionJournal(journalPath)
	if err != nil {
		t.Fatal(err)
	}
	j.Phase = transaction.PhaseParentExited
	originalReplace := replaceTransactionJournalFile
	replaceTransactionJournalFile = func(string, string) error { return syscall.ERROR_ACCESS_DENIED }
	t.Cleanup(func() { replaceTransactionJournalFile = originalReplace })
	if err := writeTransactionJournal(journalPath, j); err == nil {
		t.Fatal("expected injected atomic replace failure")
	}
	got, err := readTransactionJournal(journalPath)
	if err != nil {
		t.Fatalf("previous authoritative journal became unreadable: %v", err)
	}
	if got.TransactionID != original.TransactionID || got.Phase != original.Phase {
		t.Fatalf("failed replacement changed authoritative journal: got %s/%s, want %s/%s", got.TransactionID, got.Phase, original.TransactionID, original.Phase)
	}
	entries, err := os.ReadDir(filepath.Dir(journalPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), filepath.Base(journalPath)+".") && strings.HasSuffix(entry.Name(), ".tmp") {
			t.Errorf("failed replacement left temporary journal file %q", entry.Name())
		}
	}
}

func TestWriteTransactionJournalTemporaryWriteFailurePreservesPreviousJournal(t *testing.T) {
	j, journalPath := transactionFixture(t, transaction.ActionInstall, transaction.PhasePrepared)
	j.Phase = transaction.PhaseParentExited
	originalWrite := writeJournalTemporaryFile
	writeJournalTemporaryFile = func(string, []byte) error { return syscall.Errno(112) }
	t.Cleanup(func() { writeJournalTemporaryFile = originalWrite })
	if err := writeTransactionJournal(journalPath, j); err == nil {
		t.Fatal("expected injected temporary write failure")
	}
	got, err := readTransactionJournal(journalPath)
	if err != nil {
		t.Fatalf("previous authoritative journal became unreadable: %v", err)
	}
	if got.Phase != transaction.PhasePrepared {
		t.Fatalf("temporary write failure changed authoritative phase to %s", got.Phase)
	}
}


func TestReplaceVerifiedRetriesTransientWindowsFileLocks(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "staged.exe")
	target := filepath.Join(dir, "installed.exe")
	if err := os.WriteFile(source, []byte("new-image"), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(target, []byte("old-image"), 0o600); err != nil { t.Fatal(err) }

	originalReplace, originalWait := replaceTransactionBinaryFile, waitBeforeBinaryReplaceRetry
	t.Cleanup(func() {
		replaceTransactionBinaryFile = originalReplace
		waitBeforeBinaryReplaceRetry = originalWait
	})
	attempts := 0
	replaceTransactionBinaryFile = func(from, to string) error {
		attempts++
		if attempts <= 2 { return syscall.ERROR_SHARING_VIOLATION }
		return moveFileReplaceWriteThrough(from, to)
	}
	waitBeforeBinaryReplaceRetry = func(time.Duration) {}

	if err := replaceVerified(source, target, digestBytes([]byte("new-image"))); err != nil {
		t.Fatalf("replaceVerified should recover from transient file locks: %v", err)
	}
	if attempts != 3 { t.Fatalf("replacement attempts = %d, want 3", attempts) }
	if err := verifyDigest(target, digestBytes([]byte("new-image"))); err != nil {
		t.Fatalf("replacement target does not contain the verified image: %v", err)
	}
	if _, err := os.Lstat(source); !os.IsNotExist(err) {
		t.Fatalf("staged source should be moved after success: %v", err)
	}
}

func TestReplaceVerifiedFailsClosedAfterPersistentAccessDenied(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "staged.exe")
	target := filepath.Join(dir, "installed.exe")
	if err := os.WriteFile(source, []byte("new-image"), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(target, []byte("old-image"), 0o600); err != nil { t.Fatal(err) }

	originalReplace, originalWait := replaceTransactionBinaryFile, waitBeforeBinaryReplaceRetry
	t.Cleanup(func() {
		replaceTransactionBinaryFile = originalReplace
		waitBeforeBinaryReplaceRetry = originalWait
	})
	attempts := 0
	replaceTransactionBinaryFile = func(string, string) error {
		attempts++
		return syscall.ERROR_ACCESS_DENIED
	}
	waitBeforeBinaryReplaceRetry = func(time.Duration) {}

	err := replaceVerified(source, target, digestBytes([]byte("new-image")))
	if err == nil { t.Fatal("persistent access denied must fail closed") }
	if attempts != binaryReplaceAttempts {
		t.Fatalf("replacement attempts = %d, want %d", attempts, binaryReplaceAttempts)
	}
	if err := verifyDigest(target, digestBytes([]byte("old-image"))); err != nil {
		t.Fatalf("failed replacement must preserve original target: %v", err)
	}
	if err := verifyDigest(source, digestBytes([]byte("new-image"))); err != nil {
		t.Fatalf("failed replacement must preserve staged recovery image: %v", err)
	}
}

func digestBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
