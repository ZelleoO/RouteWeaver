package sources

import (
	"crypto/sha256"
	"errors"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/config"
)

type SourceState struct {
	SchemaVersion string     `json:"schema_version"`
	SourceID      string     `json:"source_id"`
	Category      string     `json:"category"`
	Format        string     `json:"format"`
	UpdatedAt     time.Time  `json:"updated_at"`
	RawSHA256     string     `json:"raw_sha256"`
	Verification  *SignatureMetadata `json:"verification,omitempty"`
	Parsed        ParsedList `json:"parsed"`
}

// SaveSourceState atomically replaces the last-known-good normalized state.
func SaveSourceState(root string, sourceID, category, format string, snapshot SavedSnapshot, parsed ParsedList) error {
	if !safeSourceID.MatchString(sourceID) || validateParsedStats(parsed) != nil ||
		!validStateCategory(category) || !validStateFormat(format) ||
		!validSHA256(snapshot.Metadata.SHA256) || !validStateTimestamp(snapshot.Metadata.Downloaded) || !validSourceVerification(snapshot.Metadata.Verification, snapshot.Metadata.SHA256, parsed) {
		return fmt.Errorf("invalid source state identity, hash or parsed data")
	}
	if err := validateParsedCategory(category, parsed); err != nil {
		return fmt.Errorf("source state category mismatch: %w", err)
	}
	previous, previousErr := LoadSourceState(root, sourceID)
	if previousErr == nil {
		if err := validateSourceTrustTransition(previous.Verification, snapshot.Metadata.Verification); err != nil {
			return fmt.Errorf("refusing source state trust transition: %w", err)
		}
	} else if !errors.Is(previousErr, os.ErrNotExist) {
		return fmt.Errorf("load previous source state before replacement: %w", previousErr)
	}
	state := SourceState{
		SchemaVersion: "1.0", SourceID: sourceID, Category: category, Format: format,
		UpdatedAt: snapshot.Metadata.Downloaded, RawSHA256: snapshot.Metadata.SHA256, Verification: snapshot.Metadata.Verification, Parsed: parsed,
	}
	encoded, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode source state: %w", err)
	}
	path := filepath.Join(root, "state", "sources", sourceID+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create source state directory: %w", err)
	}
	if err := replaceStateAtomic(path, append(encoded, '\n')); err != nil {
		return err
	}
	return nil
}

// LoadSourceState returns the last successfully parsed source data.
func LoadSourceState(root, sourceID string) (SourceState, error) {
	if !safeSourceID.MatchString(sourceID) {
		return SourceState{}, fmt.Errorf("invalid source id %q", sourceID)
	}
	path := filepath.Join(root, "state", "sources", sourceID+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return SourceState{}, fmt.Errorf("read previous source state: %w", err)
	}
	var state SourceState
	if err := json.Unmarshal(data, &state); err != nil {
		return SourceState{}, fmt.Errorf("decode previous source state: %w", err)
	}
	if state.SchemaVersion != "1.0" || state.SourceID != sourceID ||
		!validStateCategory(state.Category) || !validStateFormat(state.Format) ||
		!validSHA256(state.RawSHA256) || !validStateTimestamp(state.UpdatedAt) || validateParsedStats(state.Parsed) != nil ||
		validateParsedCategory(state.Category, state.Parsed) != nil || !validSourceVerification(state.Verification, state.RawSHA256, state.Parsed) {
		return SourceState{}, fmt.Errorf("previous source state is invalid or incomplete")
	}
	return state, nil
}




func ValidateSourceStateTrust(source config.Source, state SourceState) error {
	if source.Signature == nil {
		if state.Verification != nil {
			return fmt.Errorf("source %q trust downgrade rejected: configuration is unsigned but cached state was signature-verified", source.ID)
		}
		return nil
	}
	if !source.Signature.RollbackProtection {
		return fmt.Errorf("source %q signed configuration requires rollback_protection: true", source.ID)
	}
	if state.Verification == nil {
		return fmt.Errorf("source %q requires a signed state but cached state is unsigned", source.ID)
	}
	if state.Verification.Type != source.Signature.Type {
		return fmt.Errorf("source %q cached signature type does not match configuration", source.ID)
	}
	fingerprint, err := SignatureKeyFingerprint(source.Signature.PublicKey)
	if err != nil || state.Verification.KeySHA256 != fingerprint {
		return fmt.Errorf("source %q cached state was verified by a different signing key", source.ID)
	}
	return nil
}

func validateSourceTrustTransition(previous, next *SignatureMetadata) error {
	if (previous == nil) != (next == nil) {
		return fmt.Errorf("signed/unsigned trust mode change requires an operator-reviewed baseline reset")
	}
	if previous == nil {
		return nil
	}
	if previous.Type != next.Type || previous.KeySHA256 != next.KeySHA256 {
		return fmt.Errorf("signature type or pinned signing key changed")
	}
	if next.Version < previous.Version {
		return fmt.Errorf("signed source version rollback: new %d, stored %d", next.Version, previous.Version)
	}
	if next.Version == previous.Version && next.EnvelopeSHA256 != previous.EnvelopeSHA256 {
		return fmt.Errorf("signed source reused version %d with different envelope content", next.Version)
	}
	return nil
}

func validSourceVerification(value *SignatureMetadata, rawSHA256 string, parsed ParsedList) bool {
	if value == nil {
		return true
	}
	if !validSignatureMetadata(value) || value.EnvelopeSHA256 != rawSHA256 || len(parsed.Prefixes) != 0 {
		return false
	}
	digest := sha256.Sum256([]byte(strings.Join(parsed.Domains, "\n") + "\n"))
	return hex.EncodeToString(digest[:]) == value.DomainsSHA256
}

func validSignatureMetadata(value *SignatureMetadata) bool {
	if value == nil {
		return true
	}
	return value.Type == "ed25519-snyfer-exact-list" &&
		value.Version > 0 && validStateTimestamp(value.BuiltAt) && value.Version == value.BuiltAt.Unix() &&
		validStateTimestamp(value.VerifiedAt) &&
		validSHA256(value.KeySHA256) && validSHA256(value.EnvelopeSHA256) &&
		validSHA256(value.DomainsSHA256)
}

func validateParsedStats(parsed ParsedList) error {
	unique := len(parsed.Domains) + len(parsed.Prefixes)
	if parsed.Stats.InputEntries <= 0 || parsed.Stats.UniqueEntries <= 0 ||
		parsed.Stats.Duplicates < 0 || parsed.Stats.RejectedEntries < 0 || parsed.Stats.UniqueEntries != unique ||
		parsed.Stats.InputEntries != parsed.Stats.UniqueEntries+parsed.Stats.Duplicates+parsed.Stats.RejectedEntries {
		return fmt.Errorf("parsed source statistics do not match stored entries")
	}
	return nil
}

// validStateTimestamp rejects missing or implausibly future timestamps. A small
// clock-skew allowance keeps states written by slightly skewed hosts usable,
// while preventing corrupt future dates from suppressing source refreshes.
func validStateTimestamp(value time.Time) bool {
	return !value.IsZero() && !value.After(time.Now().Add(5*time.Minute))
}

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validStateCategory(value string) bool {
	switch value {
	case "blocked-domains", "blocked-ipv4", "blocked-ipv6", "force-vpn", "force-direct", "blocked":
		return true
	default:
		return false
	}
}

func validStateFormat(value string) bool {
	return value == "domain-list" || value == "ip-list" || value == "mixed-list"
}

func replaceStateAtomic(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".routeweaver-state-*")
	if err != nil {
		return fmt.Errorf("create temporary source state: %w", err)
	}
	temp := file.Name()
	defer os.Remove(temp)
	if err := file.Chmod(0o640); err != nil {
		_ = file.Close()
		return fmt.Errorf("set source state permissions: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("write source state: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync source state: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close source state: %w", err)
	}
	if err := os.Rename(temp, path); err != nil {
		return fmt.Errorf("publish source state: %w", err)
	}
	return nil
}
