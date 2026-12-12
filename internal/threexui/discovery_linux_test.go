//go:build linux

package threexui

import "testing"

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
