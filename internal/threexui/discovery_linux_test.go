//go:build linux

package threexui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVerifyLoopbackListener(t *testing.T) {
	valid := "LISTEN 0 4096 127.0.0.1:13852 0.0.0.0:* users:((\"x-ui\",pid=1234,fd=3))\n"
	host, err := verifyLoopbackListener(valid, 13852, 1234)
	if err != nil || host != "127.0.0.1" {
		t.Fatalf("valid loopback listener rejected: host=%q err=%v", host, err)
	}
}

func TestVerifyLoopbackListenerRejectsPublicBind(t *testing.T) {
	public := "LISTEN 0 4096 0.0.0.0:13852 0.0.0.0:* users:((\"x-ui\",pid=1234,fd=3))\n"
	if _, err := verifyLoopbackListener(public, 13852, 1234); err == nil {
		t.Fatal("wildcard listener was accepted")
	}
}

func TestVerifyLoopbackListenerRejectsUnknownOwner(t *testing.T) {
	unknown := "LISTEN 0 4096 127.0.0.1:13852 0.0.0.0:* users:((\"other\",pid=5678,fd=3))\n"
	if _, err := verifyLoopbackListener(unknown, 13852, 1234); err == nil {
		t.Fatal("listener owned by another process was accepted")
	}
}

func TestVerifyLoopbackListenerSelectsIPv6WhenIPv4IsUnavailable(t *testing.T) {
	ipv6 := "LISTEN 0 4096 [::1]:13852 [::]:* users:((\"x-ui\",pid=1234,fd=3))\n"
	host, err := verifyLoopbackListener(ipv6, 13852, 1234)
	if err != nil || host != "::1" {
		t.Fatalf("IPv6 loopback listener rejected: host=%q err=%v", host, err)
	}
}

func TestSystemdExecPath(t *testing.T) {
	got := systemdExecPath("{ path=/usr/local/x-ui/x-ui ; argv[]=/usr/local/x-ui/x-ui setting -show ; ignore_errors=no }")
	if got != "/usr/local/x-ui/x-ui" {
		t.Fatalf("systemd executable path = %q", got)
	}
	if got := systemdExecPath("ExecStart=missing"); got != "" {
		t.Fatalf("unstructured ExecStart was accepted: %q", got)
	}
}

func TestVerifyLoopbackListenerRejectsMixedProcessOwnership(t *testing.T) {
	mixed := "LISTEN 0 4096 127.0.0.1:13852 0.0.0.0:* users:((\"x-ui\",pid=1234,fd=3),(\"other\",pid=5678,fd=4))\n"
	if _, err := verifyLoopbackListener(mixed, 13852, 1234); err == nil {
		t.Fatal("listener shared with an unrelated process was accepted")
	}
}


func TestDiscoverLocalUsesActualServiceBinaryAndLoopbackListener(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "x-ui")
	systemctl := filepath.Join(dir, "systemctl")
	ss := filepath.Join(dir, "ss")
	writeExecutable(t, binary, "#!/bin/sh\nif [ \"$1\" = setting ] && [ \"$2\" = -show ]; then\n  printf 'port: 13852\\nwebBasePath: /private-panel/\\n'\n  exit 0\nfi\nexit 2\n")
	writeExecutable(t, systemctl, "#!/bin/sh\ncase \"$*\" in\n  *--property=ExecStart*) printf '{ path=%s ; argv[]=%s setting -show ; ignore_errors=no }\\n' \"$XUI_BINARY\" \"$XUI_BINARY\" ;;\n  *--property=MainPID*) printf '1234\\n' ;;\n  *) exit 2 ;;\nesac\n")
	writeExecutable(t, ss, "#!/bin/sh\nprintf 'LISTEN 0 4096 127.0.0.1:13852 0.0.0.0:* users:((\\"x-ui\\",pid=1234,fd=3))\\n'\n")
	t.Setenv("PATH", dir)
	t.Setenv("XUI_BINARY", binary)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, err := DiscoverLocal(ctx)
	if err != nil {
		t.Fatalf("DiscoverLocal() error = %v", err)
	}
	if got.Port != 13852 || got.WebBasePath != "/private-panel/" || got.BinaryPath != binary {
		t.Fatalf("unexpected discovery result: %+v", got)
	}
	if got.BaseURL != "http://127.0.0.1:13852/private-panel/" {
		t.Fatalf("unexpected local panel URL: %q", got.BaseURL)
	}
}

func TestDiscoverLocalRejectsPublicListenerBeforeReturningPanelURL(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "x-ui")
	systemctl := filepath.Join(dir, "systemctl")
	ss := filepath.Join(dir, "ss")
	writeExecutable(t, binary, "#!/bin/sh\nprintf 'port: 13852\\nwebBasePath: /private-panel/\\n'\n")
	writeExecutable(t, systemctl, "#!/bin/sh\ncase \"$*\" in\n  *--property=ExecStart*) printf '{ path=%s ; argv[]=%s setting -show ; ignore_errors=no }\\n' \"$XUI_BINARY\" \"$XUI_BINARY\" ;;\n  *--property=MainPID*) printf '1234\\n' ;;\n  *) exit 2 ;;\nesac\n")
	writeExecutable(t, ss, "#!/bin/sh\nprintf 'LISTEN 0 4096 0.0.0.0:13852 0.0.0.0:* users:((\\"x-ui\\",pid=1234,fd=3))\\n'\n")
	t.Setenv("PATH", dir)
	t.Setenv("XUI_BINARY", binary)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := DiscoverLocal(ctx); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("expected public bind rejection, got %v", err)
	}
}

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
}


func TestDiscoverLocalRejectsListenerWithoutVerifiableProcessOwner(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "x-ui")
	systemctl := filepath.Join(dir, "systemctl")
	ss := filepath.Join(dir, "ss")
	writeExecutable(t, binary, "#!/bin/sh\nprintf 'port: 13852\\nwebBasePath: /private-panel/\\n'\n")
	writeExecutable(t, systemctl, "#!/bin/sh\ncase \"$*\" in\n  *--property=ExecStart*) printf '{ path=%s ; argv[]=%s setting -show ; ignore_errors=no }\\n' \"$XUI_BINARY\" \"$XUI_BINARY\" ;;\n  *--property=MainPID*) printf '1234\\n' ;;\n  *) exit 2 ;;\nesac\n")
	writeExecutable(t, ss, "#!/bin/sh\nprintf 'LISTEN 0 4096 127.0.0.1:13852 0.0.0.0:* users:(())\\n'\n")
	t.Setenv("PATH", dir)
	t.Setenv("XUI_BINARY", binary)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := DiscoverLocal(ctx); err == nil || !strings.Contains(err.Error(), "process owner") {
		t.Fatalf("expected listener owner verification failure, got %v", err)
	}
}
