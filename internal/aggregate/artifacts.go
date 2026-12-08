package aggregate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type ArtifactManifest struct {
	SchemaVersion string            `json:"schema_version"`
	CanPublish    bool              `json:"can_publish"`
	DomainCounts  map[string]int    `json:"domain_counts"`
	PrefixCounts  map[string]int    `json:"prefix_counts"`
	ConflictCount int               `json:"conflict_count"`
	SHA256        string            `json:"sha256,omitempty"`
}

type WrittenArtifacts struct {
	ReportPath      string
	AggregationPath string
	ManifestPath    string
}

// WriteArtifacts always writes a conflict report. It only replaces the
// last-known-good aggregation when the new result has no unresolved conflicts.
func WriteArtifacts(root string, result Result) (WrittenArtifacts, error) {
	buildDir := filepath.Join(root, "build")
	if err := os.MkdirAll(buildDir, 0o750); err != nil {
		return WrittenArtifacts{}, fmt.Errorf("create build directory: %w", err)
	}
	reportPath := filepath.Join(buildDir, "conflicts.json")
	report, err := json.MarshalIndent(result.Conflicts, "", "  ")
	if err != nil {
		return WrittenArtifacts{}, fmt.Errorf("encode conflict report: %w", err)
	}
	if err := replaceAtomic(reportPath, append(report, '\n'), 0o640); err != nil {
		return WrittenArtifacts{}, err
	}
	written := WrittenArtifacts{ReportPath: reportPath}
	if !result.CanPublish || len(result.Conflicts) != 0 {
		return written, fmt.Errorf("aggregation has %d unresolved conflict(s); last-known-good output was preserved", len(result.Conflicts))
	}

	aggregation, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return written, fmt.Errorf("encode aggregation: %w", err)
	}
	digest := sha256.Sum256(aggregation)
	manifest := ArtifactManifest{
		SchemaVersion: "1.0", CanPublish: true,
		DomainCounts: make(map[string]int), PrefixCounts: make(map[string]int),
		ConflictCount: 0, SHA256: hex.EncodeToString(digest[:]),
	}
	for category, values := range result.Domains {
		manifest.DomainCounts[category] = len(values)
	}
	for category, values := range result.Prefixes {
		manifest.PrefixCounts[category] = len(values)
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return written, fmt.Errorf("encode aggregation manifest: %w", err)
	}
	aggregationPath := filepath.Join(buildDir, "aggregation.json")
	manifestPath := filepath.Join(buildDir, "manifest.json")
	if err := replaceAtomic(aggregationPath, append(aggregation, '\n'), 0o640); err != nil {
		return written, err
	}
	if err := replaceAtomic(manifestPath, append(manifestBytes, '\n'), 0o640); err != nil {
		return written, err
	}
	written.AggregationPath = aggregationPath
	written.ManifestPath = manifestPath
	return written, nil
}

func replaceAtomic(path string, data []byte, mode os.FileMode) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".routeweaver-build-*")
	if err != nil {
		return fmt.Errorf("create temporary build artifact: %w", err)
	}
	temp := file.Name()
	defer os.Remove(temp)
	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		return fmt.Errorf("set build artifact permissions: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("write build artifact: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync build artifact: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close build artifact: %w", err)
	}
	if err := os.Rename(temp, path); err != nil {
		return fmt.Errorf("publish build artifact: %w", err)
	}
	return nil
}
