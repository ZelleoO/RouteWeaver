package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const activationJournalName = ".routeweaver-activation.json"
const activationLockName = ".routeweaver-activation.lock"

type ServiceController interface {
	Stop(context.Context) error
	Start(context.Context) error
	Health(context.Context) error
}

type ServicePathVerifier interface {
	VerifyPaths(context.Context, string, string) error
}

type activationJournal struct {
	SchemaVersion string `json:"schema_version"`
	Phase         string `json:"phase"`
	ActiveDir     string `json:"active_dir"`
	StageDir      string `json:"stage_dir"`
	BackupDir     string `json:"backup_dir"`
}

// Activate replaces one complete Xray directory with a previously validated
// staging directory. The old directory is retained at backupDir until the
// operator removes it. All directories must be siblings on one filesystem.
// ActivationVerifier performs optional end-to-end checks after the new service
// is healthy but before the transaction is committed. A failed verifier causes
// the same guarded rollback as a failed service health check.
type ActivationVerifier func(context.Context) error

// Activate preserves the original service-health-only activation contract.
func Activate(ctx context.Context, activeDir, stageDir, backupDir, xrayBinary string, service ServiceController) error {
	return ActivateWithVerifier(ctx, activeDir, stageDir, backupDir, xrayBinary, service, nil)
}

// ActivateWithVerifier optionally verifies real traffic before committing the
// activation. A failed verification restores the previous complete bundle.
func ActivateWithVerifier(ctx context.Context, activeDir, stageDir, backupDir, xrayBinary string, service ServiceController, verifier ActivationVerifier) error {
	if service == nil {
		return errors.New("service controller is required")
	}
	journal, parent, err := newActivationJournal(activeDir, stageDir, backupDir)
	if err != nil {
		return err
	}
	if err := validateActivationParent(parent); err != nil {
		return err
	}
	unlock, err := acquireActivationLock(parent)
	if err != nil {
		return err
	}
	defer unlock()

	if err := validateActivationInputs(journal); err != nil {
		return err
	}
	if verifier, ok := service.(ServicePathVerifier); ok {
		if err := verifier.VerifyPaths(ctx, journal.ActiveDir, xrayBinary); err != nil {
			return fmt.Errorf("systemd unit does not target the managed active directory: %w", err)
		}
	}
	if err := validateBundleWithXray(ctx, journal.StageDir, xrayBinary); err != nil {
		return fmt.Errorf("staged Xray bundle failed final validation: %w", err)
	}
	journalPath := filepath.Join(parent, activationJournalName)
	if _, err := os.Lstat(journalPath); err == nil {
		return errors.New("an unfinished Xray activation journal exists; run recovery before starting another activation")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect activation journal: %w", err)
	}
	if err := writeActivationJournal(journalPath, journal); err != nil {
		return err
	}
	setPhase := func(phase string) error {
		journal.Phase = phase
		return writeActivationJournal(journalPath, journal)
	}

	if err := setPhase("stopping"); err != nil {
		return err
	}
	if err := service.Stop(ctx); err != nil {
		recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		startErr := service.Start(recoveryCtx)
		if startErr == nil {
			startErr = service.Health(recoveryCtx)
		}
		if startErr == nil {
			if removeErr := os.Remove(journalPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				startErr = fmt.Errorf("remove activation journal after service recovery: %w", removeErr)
			} else {
				startErr = syncDirectory(parent)
			}
		}
		return errors.Join(fmt.Errorf("stop Xray service: %w", err), startErr)
	}
	if err := setPhase("stopped"); err != nil {
		return restoreActivation(ctx, journalPath, journal, xrayBinary, service, fmt.Errorf("record stopped state: %w", err))
	}
	if err := os.Rename(journal.ActiveDir, journal.BackupDir); err != nil {
		return restoreActivation(ctx, journalPath, journal, xrayBinary, service, fmt.Errorf("move active Xray directory to backup: %w", err))
	}
	if err := syncDirectory(parent); err != nil {
		return restoreActivation(ctx, journalPath, journal, xrayBinary, service, fmt.Errorf("sync activation directory after backup rename: %w", err))
	}
	if err := setPhase("old_moved"); err != nil {
		return restoreActivation(ctx, journalPath, journal, xrayBinary, service, fmt.Errorf("record backup state: %w", err))
	}
	if err := os.Rename(journal.StageDir, journal.ActiveDir); err != nil {
		return restoreActivation(ctx, journalPath, journal, xrayBinary, service, fmt.Errorf("activate staged Xray directory: %w", err))
	}
	if err := syncDirectory(parent); err != nil {
		return restoreActivation(ctx, journalPath, journal, xrayBinary, service, fmt.Errorf("sync activation directory after staging rename: %w", err))
	}
	if err := setPhase("new_active"); err != nil {
		return restoreActivation(ctx, journalPath, journal, xrayBinary, service, fmt.Errorf("record new active state: %w", err))
	}
	if err := service.Start(ctx); err != nil {
		return restoreActivation(ctx, journalPath, journal, xrayBinary, service, fmt.Errorf("start updated Xray service: %w", err))
	}
	if err := service.Health(ctx); err != nil {
		return restoreActivation(ctx, journalPath, journal, xrayBinary, service, fmt.Errorf("updated Xray health check failed: %w", err))
	}
	if verifier != nil {
		if err := verifier(ctx); err != nil {
			return restoreActivation(ctx, journalPath, journal, xrayBinary, service, fmt.Errorf("post-activation traffic verification failed: %w", err))
		}
	}
	if err := setPhase("complete"); err != nil {
		return restoreActivation(ctx, journalPath, journal, xrayBinary, service, fmt.Errorf("record completed activation: %w", err))
	}
	if err := os.Remove(journalPath); err != nil {
		return fmt.Errorf("activation succeeded but its journal could not be removed; keep backup %s and run recovery: %w", journal.BackupDir, err)
	}
	if err := syncDirectory(parent); err != nil {
		return fmt.Errorf("activation succeeded but transaction journal removal was not synced; keep backup %s: %w", journal.BackupDir, err)
	}
	return nil
}

// RecoverActivation rolls back an interrupted activation. If the journal says
// the new version was fully activated, it first rechecks health and keeps it
// only when the service is healthy. A stale lock left by a process crash must
// be removed manually after confirming that no RouteWeaver process is active.
func RecoverActivation(ctx context.Context, parent, xrayBinary string, service ServiceController) error {
	if service == nil {
		return errors.New("service controller is required")
	}
	parent, err := filepath.Abs(parent)
	if err != nil {
		return fmt.Errorf("resolve activation parent: %w", err)
	}
	parent = filepath.Clean(parent)
	if err := validateActivationParent(parent); err != nil {
		return err
	}
	unlock, err := acquireActivationLock(parent)
	if err != nil {
		return err
	}
	defer unlock()

	journalPath := filepath.Join(parent, activationJournalName)
	journalInfo, err := os.Lstat(journalPath)
	if err != nil {
		return fmt.Errorf("inspect activation journal: %w", err)
	}
	if !journalInfo.Mode().IsRegular() || journalInfo.Mode()&os.ModeSymlink != 0 || journalInfo.Size() > 16<<10 {
		return errors.New("activation journal must be a regular non-symlink file no larger than 16 KiB")
	}
	if err := validateActivationOwnership(journalPath); err != nil {
		return err
	}
	data, err := os.ReadFile(journalPath)
	if err != nil {
		return fmt.Errorf("read activation journal: %w", err)
	}
	var journal activationJournal
	if err := json.Unmarshal(data, &journal); err != nil {
		return fmt.Errorf("decode activation journal: %w", err)
	}
	if journal.SchemaVersion != "1.0" {
		return errors.New("unsupported activation journal schema")
	}
	switch journal.Phase {
	case "prepared", "stopping", "stopped", "old_moved", "new_active", "complete", "rollback_failed":
	default:
		return errors.New("activation journal contains an unknown transaction phase")
	}
	_, expectedParent, err := newActivationJournal(journal.ActiveDir, journal.StageDir, journal.BackupDir)
	if err != nil || expectedParent != parent {
		return errors.New("activation journal contains paths outside its parent directory")
	}
	if verifier, ok := service.(ServicePathVerifier); ok {
		if err := verifier.VerifyPaths(ctx, journal.ActiveDir, xrayBinary); err != nil {
			return fmt.Errorf("systemd unit does not target the managed active directory: %w", err)
		}
	}
	if journal.Phase == "complete" {
		if err := validateBundleWithXray(ctx, journal.ActiveDir, xrayBinary); err == nil {
			if err := service.Start(ctx); err == nil {
				if healthErr := service.Health(ctx); healthErr == nil {
					return os.Remove(journalPath)
				}
			}
		}
	}
	return rollbackActivation(ctx, journalPath, journal, xrayBinary, service)
}

func restoreActivation(ctx context.Context, journalPath string, journal activationJournal, xrayBinary string, service ServiceController, cause error) error {
	if rollbackErr := rollbackActivation(ctx, journalPath, journal, xrayBinary, service); rollbackErr != nil {
		return errors.Join(cause, fmt.Errorf("automatic rollback failed: %w", rollbackErr))
	}
	return cause
}

func rollbackActivation(ctx context.Context, journalPath string, journal activationJournal, xrayBinary string, service ServiceController) error {
	// Once rollback begins, caller cancellation must not strand Xray stopped or
	// leave a half-switched directory tree. Bound cleanup independently.
	recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	ctx = recoveryCtx
	var failures []error
	backupExists := pathExists(journal.BackupDir)
	if backupExists {
		if err := validateBundleWithXray(ctx, journal.BackupDir, xrayBinary); err != nil {
			journal.Phase = "rollback_failed"
			_ = writeActivationJournal(journalPath, journal)
			return fmt.Errorf("previous Xray backup failed validation; filesystem was left unchanged: %w", err)
		}
	} else if pathExists(journal.ActiveDir) {
		if err := validateBundleWithXray(ctx, journal.ActiveDir, xrayBinary); err != nil {
			journal.Phase = "rollback_failed"
			_ = writeActivationJournal(journalPath, journal)
			return fmt.Errorf("current Xray bundle failed validation and no backup exists: %w", err)
		}
	}
	if backupExists && pathExists(journal.ActiveDir) && pathExists(journal.StageDir) {
		journal.Phase = "rollback_failed"
		_ = writeActivationJournal(journalPath, journal)
		return errors.New("cannot preserve failed active directory because staging path already exists; filesystem and service were left unchanged")
	}
	if err := service.Stop(ctx); err != nil {
		journal.Phase = "rollback_failed"
		_ = writeActivationJournal(journalPath, journal)
		return fmt.Errorf("stop Xray before rollback; filesystem was left unchanged: %w", err)
	}
	activeExists := pathExists(journal.ActiveDir)
	backupExists = pathExists(journal.BackupDir)
	stageExists := pathExists(journal.StageDir)

	if backupExists {
		if activeExists {
			if stageExists {
				failures = append(failures, errors.New("cannot preserve failed active directory because staging path already exists"))
			} else if err := os.Rename(journal.ActiveDir, journal.StageDir); err != nil {
				failures = append(failures, fmt.Errorf("preserve failed active directory: %w", err))
			}
		}
		if !pathExists(journal.ActiveDir) {
			if err := os.Rename(journal.BackupDir, journal.ActiveDir); err != nil {
				failures = append(failures, fmt.Errorf("restore previous Xray directory: %w", err))
			}
		}
	}
	if len(failures) == 0 {
		if err := syncDirectory(filepath.Dir(journal.ActiveDir)); err != nil {
			failures = append(failures, fmt.Errorf("sync restored Xray directory: %w", err))
		}
	}
	if len(failures) == 0 {
		if err := service.Start(ctx); err != nil {
			failures = append(failures, fmt.Errorf("start restored Xray service: %w", err))
		} else if err := service.Health(ctx); err != nil {
			failures = append(failures, fmt.Errorf("restored Xray health check failed: %w", err))
		}
	}
	if len(failures) != 0 {
		journal.Phase = "rollback_failed"
		_ = writeActivationJournal(journalPath, journal)
		return errors.Join(failures...)
	}
	if err := os.Remove(journalPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove recovered activation journal: %w", err)
	}
	if err := syncDirectory(filepath.Dir(journal.ActiveDir)); err != nil {
		return fmt.Errorf("sync recovered activation journal removal: %w", err)
	}
	return nil
}

// validateBundleWithXray re-runs the pinned Xray validator immediately before
// activation or rollback. Validator output is discarded because configs may
// contain credentials and private keys.
func isGroupOrWorldWritable(mode os.FileMode) bool {
	return runtime.GOOS != "windows" && mode.Perm()&0o022 != 0
}

func validateBundleDirectory(label, path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect %s directory: %w", label, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s path must be a real directory", label)
	}
	if err := validateActivationOwnership(path); err != nil {
		return err
	}
	if isGroupOrWorldWritable(info.Mode()) {
		return fmt.Errorf("%s directory must not be group- or world-writable", label)
	}
	configInfo, err := os.Lstat(filepath.Join(path, "config.json"))
	if err != nil {
		return fmt.Errorf("%s bundle is missing config.json: %w", label, err)
	}
	if !configInfo.Mode().IsRegular() || configInfo.Mode()&os.ModeSymlink != 0 || configInfo.Size() > 32<<20 || isGroupOrWorldWritable(configInfo.Mode()) {
		return fmt.Errorf("%s config.json must be a protected regular non-symlink file no larger than 32 MiB", label)
	}
	if err := validateActivationOwnership(filepath.Join(path, "config.json")); err != nil {
		return err
	}
	assetsPath := filepath.Join(path, "assets")
	assetsInfo, err := os.Lstat(assetsPath)
	if err != nil {
		return fmt.Errorf("%s bundle is missing assets: %w", label, err)
	}
	if !assetsInfo.IsDir() || assetsInfo.Mode()&os.ModeSymlink != 0 || isGroupOrWorldWritable(assetsInfo.Mode()) {
		return fmt.Errorf("%s assets must be a protected real directory", label)
	}
	if err := validateActivationOwnership(assetsPath); err != nil {
		return err
	}
	assets, err := os.ReadDir(assetsPath)
	if err != nil {
		return fmt.Errorf("read %s assets: %w", label, err)
	}
	for _, asset := range assets {
		if asset.Name() != "geosite.dat" && asset.Name() != "geoip.dat" {
			return fmt.Errorf("%s assets contains unsupported file %q", label, asset.Name())
		}
		assetInfo, err := os.Lstat(filepath.Join(assetsPath, asset.Name()))
		if err != nil {
			return fmt.Errorf("inspect %s asset %s: %w", label, asset.Name(), err)
		}
		if !assetInfo.Mode().IsRegular() || assetInfo.Mode()&os.ModeSymlink != 0 || assetInfo.Size() > 512<<20 || isGroupOrWorldWritable(assetInfo.Mode()) {
			return fmt.Errorf("%s asset %s must be a protected regular non-symlink file no larger than 512 MiB", label, asset.Name())
		}
		if err := validateActivationOwnership(filepath.Join(assetsPath, asset.Name())); err != nil {
			return err
		}
	}
	return nil
}

func validateBundleWithXray(parent context.Context, bundleDir, xrayBinary string) error {
	if err := validateBundleDirectory("Xray", bundleDir); err != nil {
		return err
	}
	xrayBinary, err := filepath.Abs(xrayBinary)
	if err != nil {
		return fmt.Errorf("resolve Xray binary path: %w", err)
	}
	xrayBinary = filepath.Clean(xrayBinary)
	binaryInfo, err := os.Lstat(xrayBinary)
	if err != nil {
		return fmt.Errorf("inspect Xray binary: %w", err)
	}
	if !binaryInfo.Mode().IsRegular() || binaryInfo.Mode()&os.ModeSymlink != 0 || isGroupOrWorldWritable(binaryInfo.Mode()) {
		return errors.New("Xray binary must be a protected regular non-symlink file")
	}
	if err := validateActivationOwnership(xrayBinary); err != nil {
		return err
	}
	binaryDir := filepath.Dir(xrayBinary)
	binaryDirInfo, err := os.Lstat(binaryDir)
	if err != nil {
		return fmt.Errorf("inspect Xray binary directory: %w", err)
	}
	if !binaryDirInfo.IsDir() || binaryDirInfo.Mode()&os.ModeSymlink != 0 || isGroupOrWorldWritable(binaryDirInfo.Mode()) {
		return errors.New("Xray binary directory must be a protected real directory")
	}
	if err := validateActivationOwnership(binaryDir); err != nil {
		return err
	}
	configPath := filepath.Join(bundleDir, "config.json")
	assetsPath := filepath.Join(bundleDir, "assets")
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, xrayBinary, "run", "-test", "-config", configPath)
	cmd.Env = make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "XRAY_LOCATION_ASSET=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "XRAY_LOCATION_ASSET="+assetsPath)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("Xray validation timed out: %w", ctx.Err())
		}
		return errors.New("Xray rejected the bundle; validator output was suppressed to protect configuration secrets")
	}
	return nil
}

func newActivationJournal(activeDir, stageDir, backupDir string) (activationJournal, string, error) {
	paths := []*string{&activeDir, &stageDir, &backupDir}
	for _, path := range paths {
		absolute, err := filepath.Abs(*path)
		if err != nil {
			return activationJournal{}, "", fmt.Errorf("resolve activation path: %w", err)
		}
		*path = filepath.Clean(absolute)
	}
	parent := filepath.Dir(activeDir)
	if filepath.Dir(stageDir) != parent || filepath.Dir(backupDir) != parent {
		return activationJournal{}, "", errors.New("active, staging, and backup directories must share one parent directory")
	}
	if activeDir == stageDir || activeDir == backupDir || stageDir == backupDir {
		return activationJournal{}, "", errors.New("active, staging, and backup directories must be distinct")
	}
	return activationJournal{SchemaVersion: "1.0", Phase: "prepared", ActiveDir: activeDir, StageDir: stageDir, BackupDir: backupDir}, parent, nil
}

func validateActivationParent(parent string) error {
	info, err := os.Lstat(parent)
	if err != nil {
		return fmt.Errorf("inspect activation parent: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("activation parent must be a real directory")
	}
	if err := validateActivationOwnership(parent); err != nil {
		return err
	}
	if isGroupOrWorldWritable(info.Mode()) {
		return errors.New("activation parent must not be group- or world-writable")
	}
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil || filepath.Clean(resolvedParent) != parent {
		return errors.New("activation parent path must not contain symbolic links")
	}
	return nil
}

func validateActivationInputs(journal activationJournal) error {
	if err := validateActivationParent(filepath.Dir(journal.ActiveDir)); err != nil {
		return err
	}
	for label, path := range map[string]string{"active": journal.ActiveDir, "staging": journal.StageDir} {
		if err := validateBundleDirectory(label, path); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(journal.BackupDir); err == nil {
		return errors.New("backup destination already exists; refusing to overwrite it")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect backup destination: %w", err)
	}
	return nil
}

func acquireActivationLock(parent string) (func(), error) {
	path := filepath.Join(parent, activationLockName)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, errors.New("another activation may be running, or a stale activation lock exists; inspect processes before removing the lock")
		}
		return nil, fmt.Errorf("create activation lock: %w", err)
	}
	_, writeErr := file.WriteString(fmt.Sprintf("pid=%d\n", os.Getpid()))
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("write activation lock: %w", err)
	}
	return func() { _ = os.Remove(path) }, nil
}

func writeActivationJournal(path string, journal activationJournal) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("activation journal path must be a regular non-symlink file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect activation journal before writing: %w", err)
	}
	data, err := json.Marshal(journal)
	if err != nil {
		return fmt.Errorf("encode activation journal: %w", err)
	}
	data = append(data, '\n')
	file, err := os.CreateTemp(filepath.Dir(path), ".routeweaver-journal-*")
	if err != nil {
		return fmt.Errorf("create temporary activation journal: %w", err)
	}
	tempPath := file.Name()
	published := false
	defer func() {
		_ = file.Close()
		if !published {
			_ = os.Remove(tempPath)
		}
	}()
	if err := file.Chmod(0o600); err != nil {
		return fmt.Errorf("protect temporary activation journal: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		return fmt.Errorf("write temporary activation journal: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync temporary activation journal: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close temporary activation journal: %w", err)
	}
	if runtime.GOOS == "windows" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("replace activation journal: %w", err)
		}
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("publish activation journal: %w", err)
	}
	published = true
	if err := syncDirectory(filepath.Dir(path)); err != nil {
		return fmt.Errorf("sync activation journal directory: %w", err)
	}
	return nil
}

func syncDirectory(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open directory for sync: %w", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("sync directory metadata: %w", err)
	}
	return nil
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

