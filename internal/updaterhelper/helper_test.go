package updaterhelper

import (
	"runtime"
	"testing"
)

func TestHelperPlatformGuard(t *testing.T) {
	if runtime.GOOS != "windows" {
		if err := Run(nil); err == nil { t.Fatal("expected non-Windows helper to reject execution") }
		if err := Start("", "", "", "", 1); err == nil { t.Fatal("expected non-Windows start to reject execution") }
	}
}
