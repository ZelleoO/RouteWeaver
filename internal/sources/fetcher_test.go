package sources

import (
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestIsPublicSourceIP(t *testing.T) {
	tests := []struct {
		address string
		want    bool
	}{
		{"8.8.8.8", true},
		{"1.1.1.1", true},
		{"10.0.0.1", false},
		{"127.0.0.1", false},
		{"169.254.169.254", false},
		{"100.64.0.1", false},
		{"192.168.1.1", false},
		{"224.0.0.1", false},
		{"2606:4700:4700::1111", true},
		{"fd00::1", false},
		{"fe80::1", false},
		{"::1", false},
		{"2001:db8::1", false},
	}
	for _, test := range tests {
		t.Run(test.address, func(t *testing.T) {
			address := netip.MustParseAddr(test.address)
			if got := IsPublicSourceIP(address); got != test.want {
				t.Fatalf("IsPublicSourceIP(%s) = %t, want %t", test.address, got, test.want)
			}
		})
	}
}

func TestValidateHTTPSURL(t *testing.T) {
	tests := []struct {
		value string
		valid bool
	}{
		{"https://example.org/list.txt", true},
		{"http://example.org/list.txt", false},
		{"file:///etc/passwd", false},
		{"https://127.0.0.1/list.txt", false},
		{"https://169.254.169.254/latest/meta-data", false},
		{"https://user:pass@example.org/list.txt", false},
		{"https://example.org/list.txt#fragment", false},
		{"https:///missing-host", false},
	}
	for _, test := range tests {
		t.Run(test.value, func(t *testing.T) {
			_, err := validateHTTPSURL(test.value)
			if (err == nil) != test.valid {
				t.Fatalf("validateHTTPSURL(%q) error = %v, valid expected %t", test.value, err, test.valid)
			}
		})
	}
}

func TestFetchHTTPSRejectsUnsafeURLBeforeNetwork(t *testing.T) {
	_, err := FetchHTTPS(context.Background(), "https://127.0.0.1/private", FetchOptions{Timeout: time.Second})
	if err == nil || !strings.Contains(err.Error(), "non-public") {
		t.Fatalf("expected non-public URL rejection, got %v", err)
	}
}
