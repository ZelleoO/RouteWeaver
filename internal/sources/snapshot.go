package sources

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var safeSourceID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

type SnapshotMetadata struct {
	SourceID    string    `json:"source_id"`
	URL         string    `json:"url"`
	Downloaded  time.Time `json:"downloaded_at"`
	StatusCode  int       `json:"status_code"`
	ContentType string    `json:"content_type,omitempty"`
	SizeBytes   int       `json:"size_bytes"`
	SHA256      string    `json:"sha256"`
	DataFile    string    `json:"data_file"`
	Verification *SignatureMetadata `json:"verification,omitempty"`
}

type SavedSnapshot struct {
	Metadata SnapshotMetadata
	DataPath string
	MetaPath string
}

// SaveSnapshot stores an immutable raw response and a metadata sidecar.
// Both files are written atomically; an incomplete download is never published.
func SaveSnapshot(root, sourceID string, result FetchResult) (SavedSnapshot, error) {
	if !safeSourceID.MatchString(sourceID) || strings.Contains(sourceID, "..") {
		return SavedSnapshot{}, fmt.Errorf("invalid source id %q", sourceID)
	}
	if len(result.Body) == 0 {
		return SavedSnapshot{}, fmt.Errorf("refusing to save an empty source snapshot")
	}
	if result.StatusCode < 200 || result.StatusCode >= 300 {
		return SavedSnapshot{}, fmt.Errorf("refusing to save unsuccessful HTTP status %d", result.StatusCode)
	}
	downloaded := result.DownloadedAt
	if downloaded.IsZero() {
		downloaded = time.Now().UTC()
	} else {
		downloaded = downloaded.UTC()
	}
	digest := sha256.Sum256(result.Body)
	hash := hex.EncodeToString(digest[:])
	if result.Verification != nil && (!validSignatureMetadata(result.Verification) || result.Verification.EnvelopeSHA256 != hash) {
		return SavedSnapshot{}, fmt.Errorf("signature evidence does not match the raw source snapshot")
	}
	stamp := downloaded.Format("20060102T150405.000000000Z")
	dir := filepath.Join(root, "snapshots", "raw", sourceID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return SavedSnapshot{}, fmt.Errorf("create snapshot directory: %w", err)
	}
	dataName := stamp + "-" + hash[:12] + ".txt"
	metaName := stamp + "-" + hash[:12] + ".json"
	dataPath := filepath.Join(dir, dataName)
	metaPath := filepath.Join(dir, metaName)
	metadata := SnapshotMetadata{
		SourceID: sourceID, URL: result.URL, Downloaded: downloaded,
		StatusCode: result.StatusCode, ContentType: result.ContentType,
		SizeBytes: len(result.Body), SHA256: hash, DataFile: dataName, Verification: result.Verification,
	}
	encoded, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return SavedSnapshot{}, fmt.Errorf("encode snapshot metadata: %w", err)
	}
	if err := writeAtomic(dataPath, result.Body, 0o640); err != nil {
		return SavedSnapshot{}, err
	}
	if err := writeAtomic(metaPath, append(encoded, '\n'), 0o640); err != nil {
		_ = os.Remove(dataPath)
		return SavedSnapshot{}, err
	}
	return SavedSnapshot{Metadata: metadata, DataPath: dataPath, MetaPath: metaPath}, nil
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".routeweaver-*")
	if err != nil {
		return fmt.Errorf("create temporary snapshot file: %w", err)
	}
	temp := file.Name()
	defer os.Remove(temp)
	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		return fmt.Errorf("set snapshot file permissions: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("write snapshot file: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync snapshot file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close snapshot file: %w", err)
	}
	if err := os.Link(temp, path); err != nil {
		return fmt.Errorf("publish immutable snapshot file: %w", err)
	}
	if err := os.Remove(temp); err != nil {
		return fmt.Errorf("remove temporary snapshot link: %w", err)
	}
	return nil
}
