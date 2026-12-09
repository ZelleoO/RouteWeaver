//go:build linux

package deploy

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestNewSystemdServiceControllerValidatesUnitName(t *testing.T) {
	for _, unit := range []string{"xray.service", "xray@northbit.service", "my-xray.service"} {
		if _, err := NewSystemdServiceController(unit); err != nil {
			t.Errorf("valid unit %q rejected: %v", unit, err)
		}
	}
	for _, unit := range []string{"", "../xray.service", "xray service", "-xray", "xray;touch"} {
		if _, err := NewSystemdServiceController(unit); err == nil {
			t.Errorf("invalid unit %q accepted", unit)
		}
	}
}


func TestSystemdServiceVerifyPathsRequiresManagedConfigAndAssets(t *testing.T) {
	binDir := t.TempDir()
	unit := "xray.service"
	active := filepath.Join(t.TempDir(), "current")
	systemctl := filepath.Join(binDir, "systemctl")
	script := "#!/bin/sh\n" +
		"if [ \"$2\" = \"--property=ExecStart\" ]; then echo \"path=/usr/bin/xray argv[]=/usr/bin/xray run -config " + filepath.Join(active, "config.json") + "\"; exit 0; fi\n" +
		"if [ \"$2\" = \"--property=Environment\" ]; then echo \"XRAY_LOCATION_ASSET=" + filepath.Join(active, "assets") + "\"; exit 0; fi\n" +
		"exit 2\n"
	if err := os.WriteFile(systemctl, []byte(script), 0o750); err != nil { t.Fatal(err) }
	t.Setenv("PATH", binDir)
	service, err := NewSystemdServiceController(unit)
	if err != nil { t.Fatal(err) }
	if err := service.(ServicePathVerifier).VerifyPaths(context.Background(), active); err != nil {
		t.Fatalf("matching systemd paths rejected: %v", err)
	}
	if err := service.(ServicePathVerifier).VerifyPaths(context.Background(), filepath.Join(t.TempDir(), "wrong")); err == nil {
		t.Fatal("systemd unit with a different config/assets path was accepted")
	}
}
