// Package transaction defines the durable, versioned state shared by the
// Windows updater CLI and its separately launched update helper.
package transaction

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	JournalSchemaVersion   = 1
	JournalProtocolVersion = 2
)

var (
	transactionIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
	digestPattern        = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

const RollbackManifestSchemaVersion = 1

// RollbackManifest durably binds the retained previous-version backups to the
// exact installed pair. Rollback must never infer a missing helper from the
// absence of a backup file or trust a backup whose digest was not recorded
// before the update committed.
type RollbackManifest struct {
	SchemaVersion        int    `json:"schema_version"`
	TransactionID        string `json:"transaction_id"`
	PreviousCLISHA256    string `json:"previous_cli_sha256"`
	PreviousHelperSHA256 string `json:"previous_helper_sha256"`
	InstalledCLISHA256   string `json:"installed_cli_sha256"`
	InstalledHelperSHA256 string `json:"installed_helper_sha256"`
}

func (m RollbackManifest) Validate() error {
	if m.SchemaVersion != RollbackManifestSchemaVersion || !transactionIDPattern.MatchString(m.TransactionID) {
		return errors.New("rollback manifest has an unsupported schema or invalid transaction ID")
	}
	for name, digest := range map[string]string{
		"previous_cli_sha256": m.PreviousCLISHA256,
		"previous_helper_sha256": m.PreviousHelperSHA256,
		"installed_cli_sha256": m.InstalledCLISHA256,
		"installed_helper_sha256": m.InstalledHelperSHA256,
	} {
		if !digestPattern.MatchString(digest) {
			return fmt.Errorf("rollback manifest %s is not a valid SHA-256 digest", name)
		}
	}
	if m.PreviousCLISHA256 == strings.Repeat("0", 64) ||
		m.InstalledCLISHA256 == strings.Repeat("0", 64) ||
		m.InstalledHelperSHA256 == strings.Repeat("0", 64) {
		return errors.New("rollback manifest contains an invalid zero digest")
	}
	return nil
}

func EncodeRollbackManifest(m RollbackManifest) ([]byte, error) {
	if err := m.Validate(); err != nil { return nil, err }
	data, err := json.Marshal(m)
	if err != nil { return nil, err }
	if len(data) > 4<<10 { return nil, errors.New("rollback manifest exceeds size limit") }
	return append(data, '\\n'), nil
}

func DecodeRollbackManifest(data []byte) (RollbackManifest, error) {
	if len(data) == 0 || len(data) > 4<<10 || !utf8.Valid(data) {
		return RollbackManifest{}, errors.New("rollback manifest has an invalid size or encoding")
	}
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return RollbackManifest{}, fmt.Errorf("rollback manifest contains ambiguous JSON: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var manifest RollbackManifest
	if err := decoder.Decode(&manifest); err != nil { return RollbackManifest{}, fmt.Errorf("decode rollback manifest: %w", err) }
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF { return RollbackManifest{}, errors.New("rollback manifest contains trailing JSON data") }
	if err := manifest.Validate(); err != nil { return RollbackManifest{}, err }
	return manifest, nil
}

func (m RollbackManifest) MatchesJournal(j Journal) bool {
	if j.Action == ActionInstall {
		return m.PreviousCLISHA256 == j.SHA256.CLIPrevious &&
			m.PreviousHelperSHA256 == j.SHA256.HelperPrevious &&
			m.InstalledCLISHA256 == j.SHA256.CLINew &&
			m.InstalledHelperSHA256 == j.SHA256.HelperNew
	}
	if j.Action == ActionRollback {
		return m.PreviousCLISHA256 == j.SHA256.CLINew &&
			m.PreviousHelperSHA256 == j.SHA256.HelperNew &&
			m.InstalledCLISHA256 == j.SHA256.CLIPrevious &&
			m.InstalledHelperSHA256 == j.SHA256.HelperPrevious
	}
	return false
}

type Action string

type Phase string

const (
	ActionInstall  Action = "install"
	ActionRollback Action = "rollback"

	PhasePrepared               Phase = "prepared"
	PhaseParentExited           Phase = "parent_exited"
	PhaseHelperSelfCopyVerified Phase = "helper_self_copy_verified"
	PhaseBackupsDurable         Phase = "backups_durable"
	PhaseHelperReplaced         Phase = "helper_replaced"
	PhaseCLIReplaced            Phase = "cli_replaced"
	PhaseCommitted              Phase = "committed"
	PhaseRollbackPrepared       Phase = "rollback_prepared"
	PhaseFailedPairDurable      Phase = "failed_pair_durable"
	PhaseHelperRestored         Phase = "helper_restored"
	PhaseCLIRestored            Phase = "cli_restored"
	PhaseRollbackCommitted      Phase = "rollback_committed"
)

type Journal struct {
	SchemaVersion    int       `json:"schema_version"`
	ProtocolVersion  int       `json:"protocol_version"`
	TransactionID    string    `json:"transaction_id"`
	Action           Action    `json:"action"`
	Phase            Phase     `json:"phase"`
	PendingOperation string    `json:"pending_operation,omitempty"`
	CreatedUTC       time.Time `json:"created_utc"`
	Paths            Paths     `json:"paths"`
	SHA256           Digests   `json:"sha256"`
}

type Paths struct {
	CLITarget         string `json:"cli_target"`
	HelperTarget      string `json:"helper_target"`
	CLIStage          string `json:"cli_stage"`
	HelperStage       string `json:"helper_stage"`
	HelperWorkerStage string `json:"helper_worker_stage"`
	HelperSelfCopy    string `json:"helper_self_copy"`
	CLIBackup         string `json:"cli_backup"`
	HelperBackup      string `json:"helper_backup"`
	CLIFailed         string `json:"cli_failed"`
	HelperFailed      string `json:"helper_failed"`
}

type Digests struct {
	CLINew         string `json:"cli_new"`
	HelperNew      string `json:"helper_new"`
	HelperWorker   string `json:"helper_worker"`
	CLIPrevious    string `json:"cli_previous"`
	HelperPrevious string `json:"helper_previous"`
}

func (j Journal) Validate() error {
	if j.SchemaVersion != JournalSchemaVersion || j.ProtocolVersion != JournalProtocolVersion {
		return fmt.Errorf("unsupported journal schema/protocol version %d/%d", j.SchemaVersion, j.ProtocolVersion)
	}
	if !transactionIDPattern.MatchString(j.TransactionID) {
		return errors.New("transaction ID must be 32 lowercase hexadecimal characters")
	}
	if j.Action != ActionInstall && j.Action != ActionRollback {
		return fmt.Errorf("unsupported transaction action %q", j.Action)
	}
	if j.CreatedUTC.IsZero() || j.CreatedUTC.Location() != time.UTC {
		return errors.New("journal creation time must be a non-zero UTC timestamp")
	}
	if !validPhase(j.Action, j.Phase) {
		return fmt.Errorf("phase %q is invalid for action %q", j.Phase, j.Action)
	}
	switch j.PendingOperation {
	case "":
	case "replace_helper":
		if j.Action != ActionInstall || j.Phase != PhaseBackupsDurable {
			return errors.New("replace_helper is invalid for this action/phase")
		}
	case "replace_cli":
		if j.Action != ActionInstall || j.Phase != PhaseHelperReplaced {
			return errors.New("replace_cli is invalid for this action/phase")
		}
	case "restore_helper":
		if j.Action != ActionRollback || j.Phase != PhaseFailedPairDurable {
			return errors.New("restore_helper is invalid for this action/phase")
		}
	case "remove_helper":
		if j.Action != ActionRollback || j.Phase != PhaseFailedPairDurable {
			return errors.New("remove_helper is invalid for this action/phase")
		}
	case "restore_cli":
		if j.Action != ActionRollback || j.Phase != PhaseHelperRestored {
			return errors.New("restore_cli is invalid for this action/phase")
		}
	default:
		return fmt.Errorf("unknown pending operation %q", j.PendingOperation)
	}
	if err := j.validatePaths(); err != nil {
		return err
	}
	for name, value := range map[string]string{
		"cli_new":         j.SHA256.CLINew,
		"helper_new":      j.SHA256.HelperNew,
		"helper_worker":   j.SHA256.HelperWorker,
		"cli_previous":    j.SHA256.CLIPrevious,
		"helper_previous": j.SHA256.HelperPrevious,
	} {
		if !digestPattern.MatchString(value) {
			return fmt.Errorf("%s digest must be 64 lowercase hexadecimal characters", name)
		}
	}
	if j.SHA256.HelperPrevious == strings.Repeat("0", 64) && j.Action != ActionInstall {
		return errors.New("a missing previous helper is permitted only for an install transaction")
	}
	if j.Action == ActionInstall && j.SHA256.HelperNew == strings.Repeat("0", 64) {
		return errors.New("install transaction requires a helper payload")
	}
	if j.Action == ActionInstall && j.SHA256.HelperWorker != j.SHA256.HelperNew {
		return errors.New("install worker digest must match the verified helper payload digest")
	}
	if j.Action == ActionRollback && j.SHA256.HelperWorker != j.SHA256.HelperPrevious {
		return errors.New("rollback worker digest must match the currently installed helper digest")
	}
	if j.Action == ActionRollback && j.Phase == PhaseFailedPairDurable {
		legacyRollback := j.SHA256.HelperNew == strings.Repeat("0", 64)
		if legacyRollback && j.PendingOperation != "" && j.PendingOperation != "remove_helper" {
			return errors.New("legacy rollback permits only a durable remove_helper operation in failed_pair_durable")
		}
		if !legacyRollback && j.PendingOperation == "remove_helper" {
			return errors.New("remove_helper is valid only when rollback restores a CLI-only installation")
		}
	}
	return nil
}

func (j Journal) validatePaths() error {
	p := j.Paths
	paths := []struct{ name, value, base string }{
		{"cli_target", p.CLITarget, "routeweaver.exe"},
		{"helper_target", p.HelperTarget, "routeweaver-update-helper.exe"},
		{"cli_stage", p.CLIStage, ".routeweaver-update-" + j.TransactionID + "-cli.stage.exe"},
		{"helper_stage", p.HelperStage, ".routeweaver-update-" + j.TransactionID + "-helper.stage.exe"},
		{"helper_worker_stage", p.HelperWorkerStage, ".routeweaver-update-" + j.TransactionID + "-helper-worker.stage.exe"},
		{"helper_self_copy", p.HelperSelfCopy, ".routeweaver-update-" + j.TransactionID + "-helper.self.exe"},
		{"cli_backup", p.CLIBackup, "routeweaver.exe.previous"},
		{"helper_backup", p.HelperBackup, "routeweaver-update-helper.exe.previous"},
		{"cli_failed", p.CLIFailed, "routeweaver-failed-" + j.TransactionID + ".exe"},
		{"helper_failed", p.HelperFailed, "routeweaver-update-helper-failed-" + j.TransactionID + ".exe"},
	}
	if !filepath.IsAbs(p.CLITarget) {
		return errors.New("journal paths must be absolute")
	}
	dir := filepath.Clean(filepath.Dir(p.CLITarget))
	seen := make(map[string]bool, len(paths))
	for _, item := range paths {
		if !filepath.IsAbs(item.value) {
			return fmt.Errorf("journal path %s must be absolute", item.name)
		}
		clean := filepath.Clean(item.value)
		if clean != item.value || filepath.Clean(filepath.Dir(clean)) != dir || filepath.Base(clean) != item.base {
			return fmt.Errorf("journal path %s does not match the transaction path policy", item.name)
		}
		key := strings.ToLower(clean)
		if seen[key] {
			return fmt.Errorf("journal path %s aliases another transaction path", item.name)
		}
		seen[key] = true
	}
	return nil
}

func (j Journal) Advance(next Phase) (Journal, error) {
	if !allowedTransition(j.Action, j.Phase, next) {
		return j, fmt.Errorf("invalid %s phase transition: %s -> %s", j.Action, j.Phase, next)
	}
	j.Phase = next
	return j, nil
}

func validPhase(action Action, phase Phase) bool {
	if action == ActionInstall {
		switch phase {
		case PhasePrepared, PhaseParentExited, PhaseHelperSelfCopyVerified, PhaseBackupsDurable, PhaseHelperReplaced, PhaseCLIReplaced, PhaseCommitted:
			return true
		}
	}
	if action == ActionRollback {
		switch phase {
		case PhaseRollbackPrepared, PhaseParentExited, PhaseFailedPairDurable, PhaseHelperRestored, PhaseCLIRestored, PhaseRollbackCommitted:
			return true
		}
	}
	return false
}

func allowedTransition(action Action, current, next Phase) bool {
	var sequence []Phase
	if action == ActionInstall {
		sequence = []Phase{PhasePrepared, PhaseParentExited, PhaseHelperSelfCopyVerified, PhaseBackupsDurable, PhaseHelperReplaced, PhaseCLIReplaced, PhaseCommitted}
	} else if action == ActionRollback {
		sequence = []Phase{PhaseRollbackPrepared, PhaseParentExited, PhaseFailedPairDurable, PhaseHelperRestored, PhaseCLIRestored, PhaseRollbackCommitted}
	} else {
		return false
	}
	for i := 0; i+1 < len(sequence); i++ {
		if sequence[i] == current {
			return sequence[i+1] == next
		}
	}
	return false
}

// DecodeJournal strictly decodes a bounded journal. Unknown fields and
// trailing JSON are rejected so a newer or malformed protocol cannot be
// mistaken for a recoverable transaction.
func DecodeJournal(data []byte) (Journal, error) {
	if len(data) == 0 || len(data) > 64<<10 {
		return Journal{}, errors.New("transaction journal has an invalid size")
	}
	if !utf8.Valid(data) {
		return Journal{}, errors.New("transaction journal is not valid UTF-8")
	}
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return Journal{}, fmt.Errorf("transaction journal contains ambiguous JSON: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var journal Journal
	if err := decoder.Decode(&journal); err != nil {
		return Journal{}, fmt.Errorf("decode transaction journal: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return Journal{}, errors.New("transaction journal contains trailing JSON data")
	}
	if err := journal.Validate(); err != nil {
		return Journal{}, err
	}
	return journal, nil
}

// rejectDuplicateJSONKeys rejects duplicate object members at every nesting
// level. encoding/json otherwise accepts duplicate keys and silently keeps the
// last value, which makes a security-sensitive journal representation
// ambiguous across implementations.
func rejectDuplicateJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := scanJSONValue(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return errors.New("multiple top-level JSON values")
		}
		return err
	}
	return nil
}

func scanJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return errors.New("object member name is not a string")
			}
			if _, exists := seen[key]; exists {
				return fmt.Errorf("duplicate object member %q", key)
			}
			seen[key] = struct{}{}
			if err := scanJSONValue(decoder); err != nil {
				return err
			}
		}
		closing, err := decoder.Token()
		if err != nil || closing != json.Delim('}') {
			return errors.New("unterminated JSON object")
		}
	case '[':
		for decoder.More() {
			if err := scanJSONValue(decoder); err != nil {
				return err
			}
		}
		closing, err := decoder.Token()
		if err != nil || closing != json.Delim(']') {
			return errors.New("unterminated JSON array")
		}
	default:
		return fmt.Errorf("unexpected JSON delimiter %q", delimiter)
	}
	return nil
}

func EncodeJournal(j Journal) ([]byte, error) {
	if err := j.Validate(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(j)
	if err != nil {
		return nil, err
	}
	if len(data) > 64<<10 {
		return nil, errors.New("transaction journal exceeds size limit")
	}
	return append(data, '\n'), nil
}
