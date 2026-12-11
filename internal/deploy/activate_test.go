package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeService struct {
	stopErr   error
	startErr  error
	healthErr error
	stops     int
	starts    int
	health    int
}

func (s *fakeService) Stop(context.Context) error { s.stops++; return s.stopErr }
func (s *fakeService) Start(context.Context) error { s.starts++; return s.startErr }
func (s *fakeService) Health(context.Context) error { s.health++; return s.healthErr }

func makeActivationBundle(t *testing.T, path, config string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(path, "assets"), 0o700); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(path, "config.json"), []byte(config), 0o600); err != nil { t.Fatal(err) }
}

func TestActivateKeepsBackupAfterHealthySwitch(t *testing.T) {
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "old")
	makeActivationBundle(t, stage, "new")
	service := &fakeService{}
	if err := Activate(context.Background(), active, stage, backup, fakeXrayWithAssets(t), service); err != nil { t.Fatal(err) }
	got, err := os.ReadFile(filepath.Join(active, "config.json")); if err != nil { t.Fatal(err) }
	if string(got) != "new" { t.Fatalf("active config = %q, want new", got) }
	got, err = os.ReadFile(filepath.Join(backup, "config.json")); if err != nil { t.Fatal(err) }
	if string(got) != "old" { t.Fatalf("backup config = %q, want old", got) }
	if service.stops != 1 || service.starts != 1 || service.health != 1 { t.Fatalf("unexpected service calls: %+v", service) }
	if _, err := os.Lstat(filepath.Join(parent, activationJournalName)); !os.IsNotExist(err) { t.Fatalf("journal should be removed after success: %v", err) }
}

func TestActivateRollsBackWhenNewServiceFailsHealth(t *testing.T) {
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "old")
	makeActivationBundle(t, stage, "new")
	service := &fakeService{healthErr: errors.New("unhealthy")}
	err := Activate(context.Background(), active, stage, backup, fakeXrayWithAssets(t), service)
	if err == nil || !strings.Contains(err.Error(), "health check failed") { t.Fatalf("expected health failure, got %v", err) }
	got, readErr := os.ReadFile(filepath.Join(active, "config.json")); if readErr != nil { t.Fatal(readErr) }
	if string(got) != "old" { t.Fatalf("active config after rollback = %q, want old", got) }
	got, readErr = os.ReadFile(filepath.Join(stage, "config.json")); if readErr != nil { t.Fatal(readErr) }
	if string(got) != "new" { t.Fatalf("failed new config should be preserved at stage path, got %q", got) }
	if _, err := os.Lstat(backup); !os.IsNotExist(err) { t.Fatalf("backup should be restored to active path, stat error: %v", err) }
}

func TestActivateRefusesOverwriteBackup(t *testing.T) {
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "old")
	makeActivationBundle(t, stage, "new")
	if err := os.Mkdir(backup, 0o700); err != nil { t.Fatal(err) }
	service := &fakeService{}
	if err := Activate(context.Background(), active, stage, backup, fakeXrayWithAssets(t), service); err == nil { t.Fatal("existing backup was overwritten") }
	if service.stops != 0 { t.Fatal("service was stopped despite preflight failure") }
}

func TestRecoverActivationRestoresBackupAfterInterruptedSwitch(t *testing.T) {
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "new")
	makeActivationBundle(t, backup, "old")
	journal := activationJournal{SchemaVersion:"1.0",Phase:"new_active",ActiveDir:active,StageDir:stage,BackupDir:backup}
	if err := writeActivationJournal(filepath.Join(parent, activationJournalName), journal); err != nil { t.Fatal(err) }
	service := &fakeService{}
	if err := RecoverActivation(context.Background(), parent, fakeXrayWithAssets(t), service); err != nil { t.Fatal(err) }
	got, err := os.ReadFile(filepath.Join(active, "config.json")); if err != nil { t.Fatal(err) }
	if string(got) != "old" { t.Fatalf("recovered config = %q, want old", got) }
	got, err = os.ReadFile(filepath.Join(stage, "config.json")); if err != nil { t.Fatal(err) }
	if string(got) != "new" { t.Fatalf("interrupted config was not preserved: %q", got) }
	if service.starts != 1 || service.health != 1 { t.Fatalf("restored service was not checked: %+v", service) }
}

func TestRecoverActivationRejectsJournalPathEscape(t *testing.T) {
	parent := t.TempDir()
	outside := t.TempDir()
	journal := activationJournal{SchemaVersion:"1.0",Phase:"new_active",ActiveDir:filepath.Join(outside,"current"),StageDir:filepath.Join(outside,"stage"),BackupDir:filepath.Join(outside,"backup")}
	if err := writeActivationJournal(filepath.Join(parent, activationJournalName), journal); err != nil { t.Fatal(err) }
	if err := RecoverActivation(context.Background(), parent, fakeXrayWithAssets(t), &fakeService{}); err == nil { t.Fatal("journal path escape was accepted") }
}


func TestActivateDoesNotSwitchFilesWhenServiceCannotStop(t *testing.T) {
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "old")
	makeActivationBundle(t, stage, "new")
	service := &fakeService{stopErr: errors.New("stop refused")}
	if err := Activate(context.Background(), active, stage, backup, fakeXrayWithAssets(t), service); err == nil {
		t.Fatal("expected service stop failure")
	}
	got, err := os.ReadFile(filepath.Join(active, "config.json"))
	if err != nil { t.Fatal(err) }
	if string(got) != "old" { t.Fatalf("active config changed while service could not stop: %q", got) }
	if _, err := os.Stat(backup); !os.IsNotExist(err) { t.Fatalf("backup should not have been created: %v", err) }
	if service.starts != 1 || service.health != 1 { t.Fatalf("service was not restored after stop refusal: %+v", service) }
	if _, err := os.Lstat(filepath.Join(parent, activationJournalName)); !os.IsNotExist(err) {
		t.Fatalf("journal should be removed after successful service recovery: %v", err)
	}
}

func TestActivateRejectsSymlinkedGeoDataAsset(t *testing.T) {
	if os.PathSeparator == '\\' { t.Skip("POSIX permission bits are not portable to Windows") }
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "old")
	makeActivationBundle(t, stage, "new")
	outside := filepath.Join(parent, "outside.dat")
	if err := os.WriteFile(outside, []byte("external"), 0o600); err != nil { t.Fatal(err) }
	if err := os.Symlink(outside, filepath.Join(stage, "assets", "geoip.dat")); err != nil { t.Fatal(err) }
	service := &fakeService{}
	if err := Activate(context.Background(), active, stage, backup, fakeXrayWithAssets(t), service); err == nil {
		t.Fatal("symlinked GeoData asset was accepted")
	}
	if service.stops != 0 { t.Fatal("service was stopped despite unsafe staging bundle") }
}


func TestActivateRejectsStageWhenFinalXrayValidationFails(t *testing.T) {
	if os.PathSeparator == '\\' { t.Skip("POSIX permission bits are not portable to Windows") }
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "old")
	makeActivationBundle(t, stage, "new")
	xray := filepath.Join(t.TempDir(), "xray-reject")
	if err := os.WriteFile(xray, []byte("#!/bin/sh\nexit 9\n"), 0o750); err != nil { t.Fatal(err) }
	service := &fakeService{}
	err := Activate(context.Background(), active, stage, backup, xray, service)
	if err == nil || !strings.Contains(err.Error(), "final validation") { t.Fatalf("expected final Xray validation failure, got %v", err) }
	if service.stops != 0 { t.Fatal("service was stopped before staging passed Xray validation") }
	if _, err := os.Stat(backup); !os.IsNotExist(err) { t.Fatalf("backup should not exist after preflight failure: %v", err) }
}


func TestActivateRejectsGroupWritableStagingAssets(t *testing.T) {
	if os.PathSeparator == '\\' { t.Skip("POSIX permission bits are not portable to Windows") }
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "old")
	makeActivationBundle(t, stage, "new")
	if err := os.Chmod(filepath.Join(stage, "assets"), 0o770); err != nil { t.Fatal(err) }
	service := &fakeService{}
	if err := Activate(context.Background(), active, stage, backup, fakeXrayWithAssets(t), service); err == nil {
		t.Fatal("group-writable staging assets directory was accepted")
	}
	if service.stops != 0 { t.Fatal("service was stopped despite insecure staging permissions") }
}

func TestActivateRejectsGroupWritableParent(t *testing.T) {
	if os.PathSeparator == '\\' { t.Skip("POSIX permission bits are not portable to Windows") }
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "old")
	makeActivationBundle(t, stage, "new")
	if err := os.Chmod(parent, 0o770); err != nil { t.Fatal(err) }
	service := &fakeService{}
	if err := Activate(context.Background(), active, stage, backup, fakeXrayWithAssets(t), service); err == nil {
		t.Fatal("group-writable activation parent was accepted")
	}
	if service.stops != 0 { t.Fatal("service was stopped despite insecure parent permissions") }
}


type cancelOnFirstHealthService struct {
	cancel context.CancelFunc
	stops, starts, health int
}

func (s *cancelOnFirstHealthService) Stop(ctx context.Context) error {
	s.stops++
	return ctx.Err()
}
func (s *cancelOnFirstHealthService) Start(ctx context.Context) error {
	s.starts++
	return ctx.Err()
}
func (s *cancelOnFirstHealthService) Health(ctx context.Context) error {
	s.health++
	if s.health == 1 {
		s.cancel()
		return errors.New("simulated failed health check")
	}
	return ctx.Err()
}

func TestActivateRollbackSurvivesCallerContextCancellation(t *testing.T) {
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "old")
	makeActivationBundle(t, stage, "new")
	ctx, cancel := context.WithCancel(context.Background())
	service := &cancelOnFirstHealthService{cancel: cancel}
	err := Activate(ctx, active, stage, backup, fakeXrayWithAssets(t), service)
	if err == nil || !strings.Contains(err.Error(), "health check failed") {
		t.Fatalf("expected activation health failure, got %v", err)
	}
	got, readErr := os.ReadFile(filepath.Join(active, "config.json"))
	if readErr != nil { t.Fatal(readErr) }
	if string(got) != "old" { t.Fatalf("active config after cancelled-context rollback = %q, want old", got) }
	if service.stops != 2 || service.starts != 2 || service.health != 2 {
		t.Fatalf("rollback did not complete using its independent context: %+v", service)
	}
	if _, err := os.Lstat(filepath.Join(parent, activationJournalName)); !os.IsNotExist(err) {
		t.Fatalf("journal should be removed after successful rollback: %v", err)
	}
}


func TestRecoverActivationRejectsRollbackCollisionBeforeStoppingService(t *testing.T) {
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "new")
	makeActivationBundle(t, stage, "unexpected")
	makeActivationBundle(t, backup, "old")
	journal := activationJournal{SchemaVersion: "1.0", Phase: "new_active", ActiveDir: active, StageDir: stage, BackupDir: backup}
	if err := writeActivationJournal(filepath.Join(parent, activationJournalName), journal); err != nil { t.Fatal(err) }
	service := &fakeService{}
	err := RecoverActivation(context.Background(), parent, fakeXrayWithAssets(t), service)
	if err == nil || !strings.Contains(err.Error(), "staging path already exists") {
		t.Fatalf("expected rollback path collision error, got %v", err)
	}
	if service.stops != 0 || service.starts != 0 {
		t.Fatalf("service was touched despite rollback collision: %+v", service)
	}
	got, readErr := os.ReadFile(filepath.Join(active, "config.json"))
	if readErr != nil { t.Fatal(readErr) }
	if string(got) != "new" { t.Fatalf("active config changed after rejected rollback: %q", got) }
}


func TestActivateWithVerifierRollsBackWhenTrafficProbeFails(t *testing.T) {
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "old")
	makeActivationBundle(t, stage, "new")
	service := &fakeService{}
	verifierCalls := 0
	err := ActivateWithVerifier(context.Background(), active, stage, backup, fakeXrayWithAssets(t), service, func(context.Context) error {
		verifierCalls++
		return errors.New("controlled HTTPS endpoint unavailable")
	})
	if err == nil || !strings.Contains(err.Error(), "post-activation traffic verification failed") {
		t.Fatalf("expected traffic verification failure, got %v", err)
	}
	if verifierCalls != 1 { t.Fatalf("traffic verifier calls=%d, want 1", verifierCalls) }
	got, readErr := os.ReadFile(filepath.Join(active, "config.json"))
	if readErr != nil { t.Fatal(readErr) }
	if string(got) != "old" { t.Fatalf("active config after traffic failure rollback=%q, want old", got) }
	got, readErr = os.ReadFile(filepath.Join(stage, "config.json"))
	if readErr != nil { t.Fatal(readErr) }
	if string(got) != "new" { t.Fatalf("failed new config was not preserved: %q", got) }
	if service.stops != 2 || service.starts != 2 || service.health != 2 {
		t.Fatalf("traffic failure did not trigger a complete service rollback: %+v", service)
	}
}

func TestActivateWithVerifierCommitsOnlyAfterTrafficPasses(t *testing.T) {
	parent := t.TempDir()
	active, stage, backup := filepath.Join(parent, "current"), filepath.Join(parent, "stage"), filepath.Join(parent, "backup")
	makeActivationBundle(t, active, "old")
	makeActivationBundle(t, stage, "new")
	service := &fakeService{}
	verified := false
	err := ActivateWithVerifier(context.Background(), active, stage, backup, fakeXrayWithAssets(t), service, func(context.Context) error {
		verified = true
		return nil
	})
	if err != nil { t.Fatal(err) }
	if !verified { t.Fatal("traffic verifier was not called before commit") }
	if _, err := os.Stat(filepath.Join(backup, "config.json")); err != nil { t.Fatalf("previous bundle backup missing: %v", err) }
}
