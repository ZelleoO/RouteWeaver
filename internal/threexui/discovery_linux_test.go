//go:build linux

package threexui

import "testing"

func TestVerifyLoopbackListener(t *testing.T) {
	valid := "LISTEN 0 4096 127.0.0.1:13852 0.0.0.0:* users:((\"x-ui\",pid=1234,fd=3))\n"
	if err := verifyLoopbackListener(valid, 13852, 1234); err != nil {
		t.Fatalf("valid loopback listener rejected: %v", err)
	}
}

func TestVerifyLoopbackListenerRejectsPublicBind(t *testing.T) {
	public := "LISTEN 0 4096 0.0.0.0:13852 0.0.0.0:* users:((\"x-ui\",pid=1234,fd=3))\n"
	if err := verifyLoopbackListener(public, 13852, 1234); err == nil {
		t.Fatal("wildcard listener was accepted")
	}
}

func TestVerifyLoopbackListenerRejectsUnknownOwner(t *testing.T) {
	unknown := "LISTEN 0 4096 127.0.0.1:13852 0.0.0.0:* users:((\"other\",pid=5678,fd=3))\n"
	if err := verifyLoopbackListener(unknown, 13852, 1234); err == nil {
		t.Fatal("listener owned by another process was accepted")
	}
}
