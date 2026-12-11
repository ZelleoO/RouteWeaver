package threexui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	applyTimeout = 30 * time.Second
	pollInterval = 1 * time.Second
)

type Backup struct {
	SchemaVersion    string          `json:"schemaVersion"`
	CreatedAt        time.Time       `json:"createdAt"`
	Config           json.RawMessage `json:"config"`
	OutboundTestURL  string          `json:"outboundTestUrl"`
	ConfigSHA256     string          `json:"configSha256"`
}

type ApplyResult struct {
	BackupPath   string
	BackupSHA256 string
	RuntimeState string
}

// Apply performs a guarded 3x-ui update. It saves a private, no-overwrite
// backup, re-reads the panel to detect concurrent edits, writes the complete
// template, verifies read-after-write, and checks that Xray retains its
// pre-update running/stopped state. Any uncertain or unhealthy result triggers
// a verified restore attempt. The caller must invoke this only after explicit
// operator confirmation.
func Apply(ctx context.Context, client *Client, desired Template, backupPath string) (ApplyResult, error) {
	return ApplyWithRouteAssertions(ctx, client, desired, backupPath, nil)
}

// ApplyWithRouteAssertions performs the same guarded transaction as Apply,
// then verifies that the active Xray router selects each expected outbound.
// A failed assertion triggers the same verified rollback as a failed health check.
func ApplyWithRouteAssertions(ctx context.Context, client *Client, desired Template, backupPath string, assertions []RouteAssertion) (ApplyResult, error) {
	if client == nil { return ApplyResult{}, errors.New("3x-ui client is required") }
	if len(desired.RawConfig) == 0 || len(desired.RawConfig) > maxResponseBytes || !json.Valid(desired.RawConfig) {
		return ApplyResult{}, errors.New("desired Xray template must be valid JSON and within the 4 MiB limit")
	}
	var desiredObject map[string]json.RawMessage
	if err := json.Unmarshal(desired.RawConfig, &desiredObject); err != nil || desiredObject == nil {
		return ApplyResult{}, errors.New("desired Xray template must be a JSON object")
	}
	before, err := client.GetXrayTemplate(ctx)
	if err != nil { return ApplyResult{}, fmt.Errorf("read current 3x-ui template: %w", err) }
	if err := ValidatePreviewForCurrent(before, desired.RawConfig); err != nil { return ApplyResult{}, fmt.Errorf("preview preflight: %w", err) }
	if err := ValidateRouteAssertionsForTemplate(assertions, desired.RawConfig); err != nil { return ApplyResult{}, fmt.Errorf("route assertion preflight: %w", err) }
	desired.OutboundTestURL = before.OutboundTestURL
	initialState, err := client.RuntimeStatus(ctx)
	if err != nil { return ApplyResult{}, fmt.Errorf("read initial Xray runtime state: %w", err) }
	if initialState != "running" && initialState != "stop" {
		return ApplyResult{}, fmt.Errorf("refusing to apply while initial Xray state is %q", initialState)
	}
	if len(assertions) > 0 && initialState != "running" {
		return ApplyResult{}, errors.New("live route assertions require Xray to be running before apply")
	}
	baseline, err := CaptureRouteBaseline(ctx, client, assertions)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("route baseline preflight: %w", err)
	}

	backup, err := makeBackup(before)
	if err != nil { return ApplyResult{}, err }
	absoluteBackup, err := writeBackup(backupPath, backup)
	if err != nil { return ApplyResult{}, err }
	result := ApplyResult{BackupPath: absoluteBackup, BackupSHA256: backup.ConfigSHA256}

	// 3x-ui exposes no compare-and-swap API. This immediate read narrows, but
	// cannot eliminate, the race with a concurrent administrator save.
	current, err := client.GetXrayTemplate(ctx)
	if err != nil { return result, fmt.Errorf("backup saved; pre-apply recheck failed: %w", err) }
	if !sameTemplate(current, before) {
		return result, fmt.Errorf("backup saved at %s; panel configuration changed concurrently, refusing to apply", absoluteBackup)
	}
	if err := client.UpdateXrayTemplate(ctx, desired.RawConfig, before.OutboundTestURL); err != nil {
		observed, readErr := waitForTemplate(ctx, client, desired, before)
		if readErr != nil {
			return result, fmt.Errorf("update outcome is uncertain and panel state cannot be read; backup retained at %s: %w", absoluteBackup, readErr)
		}
		if observed == "original" {
			if healthErr := waitForRuntimeState(ctx, client, initialState); healthErr != nil {
				return result, rollback(ctx, client, before, initialState, absoluteBackup, "3x-ui update API failed before the template changed and Xray runtime health is not restored", baseline)
			}
			if len(baseline) > 0 {
				if routeErr := VerifyRouteBaseline(ctx, client, baseline); routeErr != nil {
					return result, rollback(ctx, client, before, initialState, absoluteBackup, "3x-ui update API failed before the template changed and the active route baseline changed: "+routeErr.Error(), baseline)
				}
			}
			return result, fmt.Errorf("3x-ui did not confirm the update; original config remains stored and runtime/route state verified; backup retained at %s: %w", absoluteBackup, err)
		}
		// Even if the target template is visible, a failed API response may
		// mean the panel could not restart/reconcile Xray. Prefer restoring
		// the known-good template over claiming a successful deployment.
		return result, rollback(ctx, client, before, initialState, absoluteBackup, "3x-ui update API reported failure or an uncertain outcome", baseline)
	}
	observed, err := waitForTemplate(ctx, client, desired, before)
	if err != nil {
		return result, rollback(ctx, client, before, initialState, absoluteBackup, "cannot verify the applied template", baseline)
	}
	if observed != "desired" {
		return result, rollback(ctx, client, before, initialState, absoluteBackup, "panel did not retain the requested template", baseline)
	}
	if err := waitForRuntimeState(ctx, client, initialState); err != nil {
		return result, rollback(ctx, client, before, initialState, absoluteBackup, "Xray runtime health check failed", baseline)
	}
	if err := VerifyRouteAssertions(ctx, client, assertions); err != nil {
		return result, rollback(ctx, client, before, initialState, absoluteBackup, "active Xray route assertion failed: "+err.Error(), baseline)
	}
	result.RuntimeState = initialState
	return result, nil
}

func makeBackup(template Template) (Backup, error) {
	canonical, err := canonicalJSON(template.RawConfig)
	if err != nil { return Backup{}, errors.New("cannot create backup from invalid current Xray config") }
	sum := sha256.Sum256(canonical)
	return Backup{
		SchemaVersion: "1.0",
		CreatedAt: time.Now().UTC(),
		Config: append(json.RawMessage(nil), template.RawConfig...),
		OutboundTestURL: template.OutboundTestURL,
		ConfigSHA256: hex.EncodeToString(sum[:]),
	}, nil
}

func writeBackup(path string, backup Backup) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil { return "", errors.New("cannot resolve backup path") }
	parent := filepath.Dir(absolute)
	if err := validateBackupDirectoryChain(parent); err != nil {
		return "", fmt.Errorf("backup parent must be an existing real directory: %w", err)
	}
	if err := validateBackupDirectoryACL(parent); err != nil {
		return "", fmt.Errorf("backup parent directory must have a protected owner/SYSTEM/Administrators DACL: %w", err)
	}
	data, err := json.MarshalIndent(backup, "", "  ")
	if err != nil { return "", errors.New("cannot encode Xray backup") }
	data = append(data, '\n')
	file, err := os.OpenFile(absolute, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil { return "", fmt.Errorf("create backup without overwriting existing files: %w", err) }
	complete := false
	defer func() {
		_ = file.Close()
		if !complete { _ = os.Remove(absolute) }
	}()
	if err := file.Chmod(0o600); err != nil { return "", errors.New("cannot restrict backup file permissions") }
	if _, err := file.Write(data); err != nil { return "", errors.New("cannot write Xray backup") }
	if err := file.Sync(); err != nil { return "", errors.New("cannot sync Xray backup") }
	if err := validateBackupFileACL(file); err != nil {
		return "", fmt.Errorf("backup ACL must restrict access to its owner, SYSTEM and Administrators: %w", err)
	}
	if err := file.Close(); err != nil { return "", errors.New("cannot close Xray backup") }
	complete = true
	return absolute, nil
}


// validateBackupDirectoryChain rejects symlink path components throughout the
// backup directory ancestry, not only the final parent. Lstat on the final
// parent alone follows symlinks in intermediate components.
func validateBackupDirectoryChain(path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return errors.New("cannot resolve backup parent")
	}
	volume := filepath.VolumeName(absolute)
	root := volume + string(os.PathSeparator)
	if volume == "" {
		root = string(os.PathSeparator)
	}
	current := filepath.Clean(root)
	check := func(candidate string) error {
		info, statErr := os.Lstat(candidate)
		if statErr != nil {
			return statErr
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("path component is not a real directory: %s", candidate)
		}
		if err := rejectBackupReparsePoint(candidate); err != nil {
			return fmt.Errorf("path component is a reparse point: %s: %w", candidate, err)
		}
		return nil
	}
	if err := check(current); err != nil {
		return err
	}
	relative, err := filepath.Rel(current, absolute)
	if err != nil {
		return err
	}
	for _, component := range strings.Split(relative, string(os.PathSeparator)) {
		if component == "" || component == "." {
			continue
		}
		current = filepath.Join(current, component)
		if err := check(current); err != nil {
			return err
		}
	}
	return nil
}

func sameTemplate(a, b Template) bool {
	aHash, aErr := configHash(a.RawConfig)
	bHash, bErr := configHash(b.RawConfig)
	return aErr == nil && bErr == nil && aHash == bHash && a.OutboundTestURL == b.OutboundTestURL
}

func configHash(raw []byte) (string, error) {
	canonical, err := canonicalJSON(raw)
	if err != nil { return "", err }
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

func canonicalJSON(raw []byte) ([]byte, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil { return nil, err }
	return json.Marshal(value)
}


func waitForTemplate(ctx context.Context, client *Client, desired, original Template) (string, error) {
	deadline, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	for {
		current, err := client.GetXrayTemplate(deadline)
		if err == nil {
			if sameTemplate(current, desired) { return "desired", nil }
			if sameTemplate(current, original) { return "original", nil }
			return "unexpected", nil
		}
		select {
		case <-deadline.Done(): return "", deadline.Err()
		case <-time.After(pollInterval):
		}
	}
}

func waitForRuntimeState(ctx context.Context, client *Client, expected string) error {
	deadline, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	for {
		state, err := client.RuntimeStatus(deadline)
		if err == nil && state == expected { return nil }
		if err == nil && state == "error" { return errors.New("Xray reports error state") }
		select {
		case <-deadline.Done(): return deadline.Err()
		case <-time.After(pollInterval):
		}
	}
}

func rollback(ctx context.Context, client *Client, original Template, expectedState, backupPath, reason string, baseline []RouteBaseline) error {
	rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), applyTimeout)
	defer cancel()
	// The write may have succeeded despite a lost response. Verify state
	// before deciding whether restoration actually failed.
	_ = client.UpdateXrayTemplate(rollbackCtx, original.RawConfig, original.OutboundTestURL)
	observed, readErr := waitForTemplate(rollbackCtx, client, original, Template{})
	if readErr != nil || observed != "desired" {
		return fmt.Errorf("%s; rollback could not be verified; preserve backup at %s", reason, backupPath)
	}
	if healthErr := waitForRuntimeState(rollbackCtx, client, expectedState); healthErr != nil {
		return fmt.Errorf("%s; original template restored but Xray health could not be confirmed; backup at %s", reason, backupPath)
	}
	verification := "original template and runtime state verified"
	if len(baseline) > 0 {
		if routeErr := VerifyRouteBaseline(rollbackCtx, client, baseline); routeErr != nil {
			return fmt.Errorf("%s; original template and runtime restored but route baseline could not be verified: %v; backup at %s", reason, routeErr, backupPath)
		}
		verification += " and route baseline verified"
	}
	return fmt.Errorf("%s; %s; backup retained at %s", reason, verification, backupPath)
}
