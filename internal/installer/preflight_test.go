package installer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hostRoot(t *testing.T, release string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o700); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "etc", "os-release"), []byte(release), 0o600); err != nil { t.Fatal(err) }
	return root
}

func tools(names ...string) func(string) (string, error) {
	available := map[string]bool{}
	for _, name := range names { available[name] = true }
	return func(name string) (string, error) {
		if available[name] { return "/usr/bin/" + name, nil }
		return "", errors.New("not found")
	}
}

func TestInspectHostAcceptsUbuntu2404AMD64(t *testing.T) {
	root := hostRoot(t, "ID=ubuntu\nVERSION_ID=\"24.04\"\n")
	got, err := InspectHost(root, "linux", "amd64", true, tools("systemctl", "ss"))
	if err != nil { t.Fatal(err) }
	if !got.Supported || got.Distribution != "ubuntu" || got.Version != "24.04" || got.InitSystem != "systemd" {
		t.Fatalf("unexpected report: %+v", got)
	}
}

func TestInspectHostAcceptsUbuntu2404ARM64(t *testing.T) {
	root := hostRoot(t, "ID=ubuntu\nVERSION_ID=24.04\n")
	got, err := InspectHost(root, "linux", "arm64", true, tools("systemctl", "ss"))
	if err != nil || !got.Supported { t.Fatalf("arm64 host rejected: report=%+v err=%v", got, err) }
}

func TestInspectHostFailsClosedForUnsupportedHost(t *testing.T) {
	root := hostRoot(t, "ID=debian\nVERSION_ID=12\n")
	got, err := InspectHost(root, "linux", "386", false, tools("systemctl"))
	if err != nil { t.Fatal(err) }
	if got.Supported || len(got.Blockers) < 4 { t.Fatalf("unsupported host was accepted: %+v", got) }
	if got.Tools[1].Found { t.Fatal("missing ss tool was reported present") }
}

func TestParseOSReleaseDoesNotExecuteShellSyntax(t *testing.T) {
	_, err := parseOSRelease("ID=ubuntu\nVERSION_ID=`touch /tmp/should-not-exist`\n")
	if err == nil || !strings.Contains(err.Error(), "command substitution") { t.Fatalf("unexpected error: %v", err) }
}

func TestInspectHostRejectsSymlinkedOSRelease(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o700); err != nil { t.Fatal(err) }
	target := filepath.Join(root, "release")
	if err := os.WriteFile(target, []byte("ID=ubuntu\nVERSION_ID=24.04\n"), 0o600); err != nil { t.Fatal(err) }
	if err := os.Symlink(target, filepath.Join(root, "etc", "os-release")); err != nil { t.Fatal(err) }
	if _, err := InspectHost(root, "linux", "amd64", true, tools("systemctl", "ss")); err == nil {
		t.Fatal("symlinked os-release was accepted")
	}
}

func TestParseOSReleaseRejectsOversizedInput(t *testing.T) {
	if _, err := parseOSRelease(strings.Repeat("A", maxOSReleaseBytes+1)); err == nil { t.Fatal("oversized input was accepted") }
}
