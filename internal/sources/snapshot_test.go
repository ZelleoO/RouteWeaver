package sources

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSaveSnapshotWritesRawDataAndMetadata(t *testing.T) {
	root := t.TempDir()
	body := []byte("example.com\n")
	result := FetchResult{
		URL: "https://example.org/list.txt", StatusCode: 200,
		ContentType: "text/plain", Body: body,
		DownloadedAt: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
	}
	saved, err := SaveSnapshot(root, "feed-one", result)
	if err != nil { t.Fatal(err) }
	got, err := os.ReadFile(saved.DataPath)
	if err != nil { t.Fatal(err) }
	if string(got) != string(body) { t.Fatalf("snapshot body mismatch: %q", got) }
	encoded, err := os.ReadFile(saved.MetaPath)
	if err != nil { t.Fatal(err) }
	var metadata SnapshotMetadata
	if err := json.Unmarshal(encoded, &metadata); err != nil { t.Fatal(err) }
	sum := sha256.Sum256(body)
	if metadata.SHA256 != hex.EncodeToString(sum[:]) { t.Fatalf("unexpected hash: %s", metadata.SHA256) }
	if metadata.SizeBytes != len(body) || metadata.DataFile != filepath.Base(saved.DataPath) {
		t.Fatalf("unexpected metadata: %+v", metadata)
	}
}

func TestSaveSnapshotRejectsUnsafeSourceID(t *testing.T) {
	_, err := SaveSnapshot(t.TempDir(), "../outside", FetchResult{StatusCode: 200, Body: []byte("x")})
	if err == nil { t.Fatal("expected source ID validation error") }
}

func TestSaveSnapshotRejectsEmptyOrFailedResponse(t *testing.T) {
	for _, result := range []FetchResult{
		{StatusCode: 200},
		{StatusCode: 503, Body: []byte("unavailable")},
	} {
		_, err := SaveSnapshot(t.TempDir(), "feed", result)
		if err == nil { t.Fatal("expected invalid snapshot response rejection") }
	}
}

func TestSaveSnapshotUsesPrivateFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not enforced on Windows")
	}
	saved, err := SaveSnapshot(t.TempDir(), "feed", FetchResult{StatusCode: 200, Body: []byte("data")})
	if err != nil { t.Fatal(err) }
	info, err := os.Stat(saved.DataPath)
	if err != nil { t.Fatal(err) }
	if info.Mode().Perm()&0o007 != 0 { t.Fatalf("snapshot is accessible by other users: %o", info.Mode().Perm()) }
	if !strings.HasSuffix(saved.DataPath, ".txt") { t.Fatalf("unexpected data path: %s", saved.DataPath) }
}

func TestSaveSnapshotDoesNotOverwriteExistingSnapshot(t *testing.T) {
	root := t.TempDir()
	downloaded := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	first := FetchResult{StatusCode: 200, Body: []byte("first"), DownloadedAt: downloaded}
	saved, err := SaveSnapshot(root, "feed", first)
	if err != nil { t.Fatal(err) }
	second := FetchResult{StatusCode: 200, Body: []byte("second"), DownloadedAt: downloaded}
	if _, err := SaveSnapshot(root, "feed", second); err == nil {
		t.Fatal("expected immutable snapshot collision error")
	}
	got, err := os.ReadFile(saved.DataPath)
	if err != nil { t.Fatal(err) }
	if string(got) != "first" { t.Fatalf("existing snapshot was overwritten: %q", got) }
}
