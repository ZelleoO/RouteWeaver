package transaction

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func validJournal(t *testing.T) Journal {
	t.Helper()
	id := strings.Repeat("a", 32)
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	return Journal{
		SchemaVersion: JournalSchemaVersion, ProtocolVersion: JournalProtocolVersion,
		TransactionID: id, Action: ActionInstall, Phase: PhasePrepared,
		CreatedUTC: time.Now().UTC(),
		Paths: Paths{
			CLITarget: path("routeweaver.exe"), HelperTarget: path("routeweaver-update-helper.exe"),
			CLIStage:          path(".routeweaver-update-" + id + "-cli.stage.exe"),
			HelperStage:       path(".routeweaver-update-" + id + "-helper.stage.exe"),
			HelperWorkerStage: path(".routeweaver-update-" + id + "-helper-worker.stage.exe"),
			HelperSelfCopy:    path(".routeweaver-update-" + id + "-helper.self.exe"),
			CLIBackup:         path("routeweaver.exe.previous"), HelperBackup: path("routeweaver-update-helper.exe.previous"),
			CLIFailed: path("routeweaver-failed-" + id + ".exe"), HelperFailed: path("routeweaver-update-helper-failed-" + id + ".exe"),
		},
		SHA256: Digests{CLINew: strings.Repeat("1", 64), HelperNew: strings.Repeat("2", 64), HelperWorker: strings.Repeat("2", 64), CLIPrevious: strings.Repeat("3", 64), HelperPrevious: strings.Repeat("4", 64)},
	}
}

func TestLegacyHelperAbsenceMarkerIsExactAndBoundToPreviousCLI(t *testing.T) {
	previous := strings.Repeat("a", 64)
	marker := LegacyHelperAbsenceMarker(previous)
	if err := ValidateLegacyHelperAbsenceMarker(marker, previous); err != nil { t.Fatalf("valid marker rejected: %v", err) }
	if err := ValidateLegacyHelperAbsenceMarker(marker, strings.Repeat("b", 64)); err == nil { t.Fatal("marker for a different CLI image must be rejected") }
	if err := ValidateLegacyHelperAbsenceMarker(append(marker, []byte("extra")...), previous); err == nil { t.Fatal("marker with trailing data must be rejected") }
	if err := ValidateLegacyHelperAbsenceMarker(marker, strings.Repeat("0", 64)); err == nil { t.Fatal("zero CLI digest must be rejected") }
}

func TestJournalValidatesAndAdvancesOnlySequentially(t *testing.T) {
	j := validJournal(t)
	if err := j.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := j.Advance(PhaseBackupsDurable); err == nil {
		t.Fatal("phase transition must not skip required verification steps")
	}
	next, err := j.Advance(PhaseParentExited)
	if err != nil {
		t.Fatal(err)
	}
	if next.Phase != PhaseParentExited {
		t.Fatalf("phase = %q", next.Phase)
	}
}

func TestJournalRequiresActionSpecificHelperWorkerDigest(t *testing.T) {
	j := validJournal(t)
	j.SHA256.HelperWorker = strings.Repeat("5", 64)
	if err := j.Validate(); err == nil {
		t.Fatal("install worker must match the verified helper payload")
	}
	j = validJournal(t)
	j.Action = ActionRollback
	j.Phase = PhaseRollbackPrepared
	j.SHA256.HelperNew, j.SHA256.HelperPrevious = j.SHA256.HelperPrevious, j.SHA256.HelperNew
	j.SHA256.HelperWorker = strings.Repeat("5", 64)
	if err := j.Validate(); err == nil {
		t.Fatal("rollback worker must match the currently installed helper")
	}
}

func TestJournalRejectsUnknownProtocolAndInvalidDigest(t *testing.T) {
	j := validJournal(t)
	j.ProtocolVersion++
	if err := j.Validate(); err == nil {
		t.Fatal("expected unsupported protocol rejection")
	}
	j = validJournal(t)
	j.SHA256.HelperNew = strings.Repeat("A", 64)
	if err := j.Validate(); err == nil {
		t.Fatal("expected uppercase digest rejection")
	}
}

func TestJournalRejectsAliasedOrUnexpectedPaths(t *testing.T) {
	j := validJournal(t)
	j.Paths.HelperBackup = j.Paths.CLIBackup
	if err := j.Validate(); err == nil {
		t.Fatal("expected aliased path rejection")
	}
	j = validJournal(t)
	j.Paths.CLIStage = filepath.Join(filepath.Dir(j.Paths.CLIStage), "attacker.exe")
	if err := j.Validate(); err == nil {
		t.Fatal("expected unexpected staging path rejection")
	}
	j = validJournal(t)
	j.Paths.CLIStage = filepath.Dir(j.Paths.CLIStage) + string(os.PathSeparator) + ".." + string(os.PathSeparator) + filepath.Base(j.Paths.CLIStage)
	if err := j.Validate(); err == nil {
		t.Fatal("expected non-canonical path rejection")
	}
}

func TestJournalStrictJSONRejectsUnknownAndTrailingFields(t *testing.T) {
	j := validJournal(t)
	data, err := EncodeJournal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeJournal(data); err != nil {
		t.Fatalf("decode valid journal: %v", err)
	}
	unknown := strings.TrimSpace(string(data))
	unknown = strings.TrimSuffix(unknown, "}") + `,"unexpected":true}`
	if _, err := DecodeJournal([]byte(unknown)); err == nil {
		t.Fatal("expected unknown journal field rejection")
	}
	if _, err := DecodeJournal(append(data, []byte(`{}`)...)); err == nil {
		t.Fatal("expected trailing JSON rejection")
	}
}

func TestJournalAllowsFirstInstallWithoutExistingHelperOnly(t *testing.T) {
	j := validJournal(t)
	j.SHA256.HelperPrevious = strings.Repeat("0", 64)
	if err := j.Validate(); err != nil {
		t.Fatalf("first-time helper install should be valid: %v", err)
	}
	j.Action = ActionRollback
	j.Phase = PhaseRollbackPrepared
	if err := j.Validate(); err == nil {
		t.Fatal("rollback must reject a missing previous helper")
	}
}

func TestJournalAllowsRollbackToLegacyInstallationWithoutHelper(t *testing.T) {
	j := validJournal(t)
	j.Action = ActionRollback
	j.Phase = PhaseRollbackPrepared
	j.SHA256.HelperNew = strings.Repeat("0", 64)
	j.SHA256.HelperPrevious = strings.Repeat("4", 64)
	j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	if err := j.Validate(); err != nil {
		t.Fatalf("valid legacy rollback journal rejected: %v", err)
	}
	j.Phase = PhaseFailedPairDurable
	j.PendingOperation = "remove_helper"
	if err := j.Validate(); err != nil {
		t.Fatalf("durable helper removal intent rejected: %v", err)
	}
	j.Phase = PhaseHelperRestored
	j.PendingOperation = ""
	if err := j.Validate(); err != nil {
		t.Fatalf("post-removal rollback phase rejected: %v", err)
	}
	j.PendingOperation = "restore_cli"
	if err := j.Validate(); err != nil {
		t.Fatalf("legacy rollback CLI restore intent rejected: %v", err)
	}
}

func TestLegacyRollbackRejectsHelperRestoreIntent(t *testing.T) {
	j := validJournal(t)
	j.Action = ActionRollback
	j.Phase = PhaseFailedPairDurable
	j.SHA256.HelperNew = strings.Repeat("0", 64)
	j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	j.PendingOperation = "restore_helper"
	if err := j.Validate(); err == nil {
		t.Fatal("legacy rollback must not accept a restore_helper intent")
	}
}

func TestJournalRejectsHelperRemovalIntentForPairedRollback(t *testing.T) {
	j := validJournal(t)
	j.Action = ActionRollback
	j.Phase = PhaseFailedPairDurable
	j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	j.PendingOperation = "remove_helper"
	if err := j.Validate(); err == nil {
		t.Fatal("remove_helper must be rejected when rollback restores a paired helper")
	}
}

func TestJournalRejectsHelperRemovalIntentOutsideFailedPairPhase(t *testing.T) {
	j := validJournal(t)
	j.Action = ActionRollback
	j.Phase = PhaseRollbackPrepared
	j.SHA256.HelperNew, j.SHA256.HelperPrevious = j.SHA256.HelperPrevious, j.SHA256.HelperNew
	j.SHA256.HelperWorker = j.SHA256.HelperPrevious
	j.PendingOperation = "remove_helper"
	if err := j.Validate(); err == nil {
		t.Fatal("remove_helper outside failed_pair_durable must be rejected")
	}
}

func TestDecodeJournalRejectsTruncatedAndPartiallyWrittenDocuments(t *testing.T) {
	j := validJournal(t)
	data, err := EncodeJournal(j)
	if err != nil {
		t.Fatal(err)
	}
	for _, cut := range []int{1, len(data) / 2, len(data) - 2} {
		if _, err := DecodeJournal(data[:cut]); err == nil {
			t.Fatalf("truncated journal at byte %d was accepted", cut)
		}
	}
	if _, err := DecodeJournal([]byte(`{"schema_version":1`)); err == nil {
		t.Fatal("partial JSON journal was accepted")
	}
}

func TestDecodeJournalRejectsDuplicateMembersAtEveryDepth(t *testing.T) {
	j := validJournal(t)
	data, err := EncodeJournal(j)
	if err != nil {
		t.Fatal(err)
	}
	base := strings.TrimSpace(string(data))
	duplicateTopLevel := strings.TrimSuffix(base, "}") + `,"schema_version":1}`
	if _, err := DecodeJournal([]byte(duplicateTopLevel)); err == nil {
		t.Fatal("duplicate top-level member was accepted")
	}
	duplicateNested := strings.Replace(base, `"paths":{`, `"paths":{"cli_target":"duplicate",`, 1)
	if _, err := DecodeJournal([]byte(duplicateNested)); err == nil {
		t.Fatal("duplicate nested member was accepted")
	}
}

func TestDecodeJournalRejectsInvalidUTF8AndOversizedInput(t *testing.T) {
	j := validJournal(t)
	data, err := EncodeJournal(j)
	if err != nil {
		t.Fatal(err)
	}
	invalidUTF8 := append(append([]byte(nil), data...), 0xff)
	if _, err := DecodeJournal(invalidUTF8); err == nil {
		t.Fatal("invalid UTF-8 was accepted")
	}
	if _, err := DecodeJournal(make([]byte, (64<<10)+1)); err == nil {
		t.Fatal("oversized journal was accepted")
	}
}

func TestDecodeJournalAcceptsTrailingWhitespaceOnly(t *testing.T) {
	j := validJournal(t)
	data, err := EncodeJournal(j)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte(" \r\n\t")...)
	if _, err := DecodeJournal(data); err != nil {
		t.Fatalf("valid journal with trailing JSON whitespace rejected: %v", err)
	}
}

func FuzzDecodeJournalNeverPanics(f *testing.F) {
	f.Add([]byte(`{"schema_version":1}`))
	f.Add([]byte(`{"x":1,"x":2}`))
	f.Add([]byte{0xff, 0xfe, 0xfd})
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = DecodeJournal(data)
	})
}
