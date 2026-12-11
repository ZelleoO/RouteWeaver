//go:build !windows

package threexui

import (
	"path/filepath"
	"testing"
)

func newBackupTestDir(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

func newBackupTestPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(newBackupTestDir(t), "backup.json")
}
