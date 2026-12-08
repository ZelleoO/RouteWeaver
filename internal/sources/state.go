package sources

import (
	"encoding/hex"\n\t"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type SourceState struct {
	SchemaVersion string     `json:"schema_version"`
	SourceID      string     `json:"source_id"`
	Category      string     `json:"category"`
	Format        string     `json:"format"`
	UpdatedAt     time.Time  `json:"updated_at"`
	RawSHA256     string     `json:"raw_sha256"`
	Parsed        ParsedList `json:"parsed"`
}

// SaveSourceState atomically replaces the last-known-good normalized state.
func SaveSourceState(root string, sourceID, category, format string, snapshot SavedSnapshot, parsed ParsedList) error {
	if !safeSourceID.MatchString(sourceID) || parsed.Stats.InputEntries == 0 || parsed.Stats.UniqueEntries == 0 || len(snapshot.Metadata.SHA256) != 64 {
		return fmt.Errorf("invalid source state identity or empty parsed data")
	}
	state := SourceState{
		SchemaVersion: "1.0", SourceID: sourceID, Category: category, Format: format,
		UpdatedAt: snapshot.Metadata.Downloaded, RawSHA256: snapshot.Metadata.SHA256, Parsed: parsed,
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
		state.Parsed.Stats.InputEntries == 0 || state.Parsed.Stats.UniqueEntries == 0 {
		return SourceState{}, fmt.Errorf("previous source state is invalid or incomplete")
	}
	return state, nil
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
