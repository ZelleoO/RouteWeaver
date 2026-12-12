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
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc", "os-release"), []byte(release), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func tools(names ...string) func(string) (string, error) {
	available := map[string]bool{}
	for _, name := range names {
		available[name] = true
	}
	return func(name string) (string, error) {
		if available[name] {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
}

func TestInspectHostAcceptsUbuntu2404AMD64(t *testing.T) {
	root := hostRoot(t, "ID=ubuntu\nVERSION_ID=\"24.04\"\n")
	got, err := InspectHost(root, "linux", "amd64", true, tools("systemctl", "ss"))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Supported || got.Distribution != "ubuntu" || got.Version != "24.04" || got.InitSystem != "systemd" {
		t.Fatalf("unexpected report: %+v", got)
	}
}

func TestInspectHostAcceptsUbuntu2404ARM64(t *testing.T) {
	root := hostRoot(t, "ID=ubuntu\nVERSION_ID=24.04\n")
	got, err := InspectHost(root, "linux", "arm64", true, tools("systemctl", "ss"))
	if err != nil || !got.Supported {
		t.Fatalf("arm64 host rejected: report=%+v err=%v", got, err)
	}
}

func TestInspectHostFailsClosedForUnsupportedHost(t *testing.T) {
	root := hostRoot(t, "ID=debian\nVERSION_ID=12\n")
	got, err := InspectHost(root, "linux", "386", false, tools("systemctl"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Supported || len(got.Blockers) < 4 {
		t.Fatalf("unsupported host was accepted: %+v", got)
	}
	if got.Tools[1].Found {
		t.Fatal("missing ss tool was reported present")
	}
}

func TestParseOSReleaseDoesNotExecuteShellSyntax(t *testing.T) {
	_, err := parseOSRelease("ID=ubuntu\nVERSION_ID=`touch /tmp/should-not-exist`\n")
	if err == nil || !strings.Contains(err.Error(), "command substitution") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInspectHostAcceptsUbuntuStandardOSReleaseSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "usr", "lib"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "usr", "lib", "os-release"), []byte("ID=ubuntu\nVERSION_ID=24.04\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../usr/lib/os-release", filepath.Join(root, "etc", "os-release")); err != nil {
		t.Skipf("symlink creation is unavailable: %v", err)
	}
	got, err := InspectHost(root, "linux", "amd64", true, tools("systemctl", "ss"))
	if err != nil || !got.Supported {
		t.Fatalf("standard Ubuntu os-release symlink rejected: report=%+v err=%v", got, err)
	}
}

func TestInspectHostRejectsUnexpectedOSReleaseSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "release")
	if err := os.WriteFile(target, []byte("ID=ubuntu\nVERSION_ID=24.04\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../release", filepath.Join(root, "etc", "os-release")); err != nil {
		t.Skipf("symlink creation is unavailable: %v", err)
	}
	if _, err := InspectHost(root, "linux", "amd64", true, tools("systemctl", "ss")); err == nil {
		t.Fatal("unexpected os-release symlink was accepted")
	}
}

func TestSystemdRuntimeActiveRequiresPID1AndRuntimeMarker(t *testing.T) {
	root := t.TempDir()
	procRoot := filepath.Join(root, "proc")
	runRoot := filepath.Join(root, "run")
	if err := os.MkdirAll(filepath.Join(procRoot, "1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runRoot, "systemd", "system"), 0o700); err != nil {
		t.Fatal(err)
	}
	comm := filepath.Join(procRoot, "1", "comm")
	if err := os.WriteFile(comm, []byte("systemd\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !SystemdRuntimeActive(procRoot, runRoot) {
		t.Fatal("active systemd runtime was not detected")
	}
	if err := os.WriteFile(comm, []byte("bash\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if SystemdRuntimeActive(procRoot, runRoot) {
		t.Fatal("non-systemd PID 1 was accepted")
	}
}

func TestParseOSReleaseRejectsOversizedInput(t *testing.T) {
	if _, err := parseOSRelease(strings.Repeat("A", maxOSReleaseBytes+1)); err == nil {
		t.Fatal("oversized input was accepted")
	}
}
