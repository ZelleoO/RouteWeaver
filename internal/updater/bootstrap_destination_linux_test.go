//go:build linux

package updater

import (
	"strings"
	"testing"
)

func TestValidateBootstrapDestinationRejectsCallerSelectedPath(t *testing.T) {
	err := validateBootstrapDestination("linux", t.TempDir()+"/routeweaver")
	if err == nil || !strings.Contains(err.Error(), "destination is fixed") {
		t.Fatalf("expected fixed-destination rejection, got %v", err)
	}
}

func TestValidateBootstrapDestinationRejectsNonLinux(t *testing.T) {
	err := validateBootstrapDestination("darwin", defaultBootstrapDestination)
	if err == nil || !strings.Contains(err.Error(), "Linux only") {
		t.Fatalf("expected Linux-only rejection, got %v", err)
	}
}
