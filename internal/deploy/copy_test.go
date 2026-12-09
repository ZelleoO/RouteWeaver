package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyBoundedFileCopiesWithoutChangingContents(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.dat")
	destination := filepath.Join(dir, "destination.dat")
	want := []byte("verified-geodata")
	if err := os.WriteFile(source, want, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyBoundedFile(source, destination, 1024, 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("copied contents = %q, want %q", got, want)
	}
	if err := copyBoundedFile(source, destination, 1024, 0o640); err == nil {
		t.Fatal("copy unexpectedly overwrote an existing destination")
	}
}

func TestCopyBoundedFileRejectsOversizedSourceBeforeCopy(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "large.dat")
	destination := filepath.Join(dir, "destination.dat")
	if err := os.WriteFile(source, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := copyBoundedFile(source, destination, 4, 0o600)
	if err == nil || !strings.Contains(err.Error(), "exceeds 4-byte limit") {
		t.Fatalf("expected size limit rejection, got %v", err)
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("destination should not exist after rejection, stat error: %v", err)
	}
}

func TestCopyBoundedFileRejectsSymlink(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("symlink creation may require elevated privileges on Windows")
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "source.dat")
	link := filepath.Join(dir, "link.dat")
	destination := filepath.Join(dir, "destination.dat")
	if err := os.WriteFile(source, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(source, link); err != nil {
		t.Fatal(err)
	}
	if err := copyBoundedFile(link, destination, 1024, 0o600); err == nil {
		t.Fatal("symlink source was accepted")
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("destination should not exist after rejection, stat error: %v", err)
	}
}
