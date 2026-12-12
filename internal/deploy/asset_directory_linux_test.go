//go:build linux

package deploy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseSystemdAssetDirectory(t *testing.T) {
	got := parseSystemdAssetDirectory("API_TOKEN=do-not-print XUI_BIN_FOLDER=/opt/x-ui/bin XRAY_LOCATION_ASSET=/opt/x-ui/assets")
	if got != "/opt/x-ui/assets" {
		t.Fatalf("asset directory = %q", got)
	}
}

func TestParseSystemdAssetDirectoryRejectsUnsafeValues(t *testing.T) {
	for _, value := range []string{
		"XRAY_LOCATION_ASSET=relative/assets",
		"XRAY_LOCATION_ASSET=/opt/x-ui/../assets",
		"XRAY_LOCATION_ASSET=/opt/x-ui/assets\\x20private",
		"API_TOKEN=secret",
	} {
		if got := parseSystemdAssetDirectory(value); got != "" {
			t.Errorf("unsafe/unrelated environment %q produced path %q", value, got)
		}
	}
}

func TestParseSystemdEnvironmentProperties(t *testing.T) {
	environment, files := parseSystemdEnvironmentProperties("Environment=XRAY_LOCATION_ASSET=/opt/x-ui/assets TOKEN=secret\nEnvironmentFiles=/etc/default/x-ui (ignore_errors=no)\n")
	if environment != "XRAY_LOCATION_ASSET=/opt/x-ui/assets TOKEN=secret" {
		t.Fatalf("unexpected environment property %q", environment)
	}
	if files != "/etc/default/x-ui (ignore_errors=no)" {
		t.Fatalf("unexpected EnvironmentFiles property %q", files)
	}
}

func TestResolveAssetDirectoryForServiceReadsOnlyKnownSystemdVariable(t *testing.T) {
	dir := t.TempDir()
	systemctl := filepath.Join(dir, "systemctl")
	assetDir := filepath.Join(dir, "assets")
	if err := os.Mkdir(assetDir, 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf 'Environment=API_TOKEN=secret XUI_BIN_FOLDER=/opt/x-ui/bin XRAY_LOCATION_ASSET=" + assetDir + "\\nEnvironmentFiles=\\n'\n"
	if err := os.WriteFile(systemctl, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ROUTEWEAVER_XRAY_ASSET_DIR", "XRAY_LOCATION_ASSET", "xray.location.asset", "XUI_BIN_FOLDER"} {
		t.Setenv(key, "")
	}
	t.Setenv("PATH", dir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, err := ResolveAssetDirectoryForService(ctx, "x-ui.service", "/usr/local/x-ui/bin/xray")
	if err != nil {
		t.Fatal(err)
	}
	if got != assetDir {
		t.Fatalf("asset directory = %q, want %q", got, assetDir)
	}
}

func TestResolveAssetDirectoryForServiceFailsClosedOnEnvironmentFiles(t *testing.T) {
	dir := t.TempDir()
	systemctl := filepath.Join(dir, "systemctl")
	assetDir := filepath.Join(dir, "assets")
	if err := os.Mkdir(assetDir, 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf 'Environment=XRAY_LOCATION_ASSET=/ignored/path\\nEnvironmentFiles=/etc/default/x-ui (ignore_errors=no)\\n'\n"
	if err := os.WriteFile(systemctl, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ROUTEWEAVER_XRAY_ASSET_DIR", "XRAY_LOCATION_ASSET", "xray.location.asset", "XUI_BIN_FOLDER"} {
		t.Setenv(key, "")
	}
	t.Setenv("PATH", dir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := ResolveAssetDirectoryForService(ctx, "x-ui.service", filepath.Join(assetDir, "xray"))
	if err == nil || !strings.Contains(err.Error(), "EnvironmentFiles") {
		t.Fatalf("expected fail-closed EnvironmentFiles error, got %v", err)
	}
}

func TestResolveAssetDirectoryForServiceUsesExplicitOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("ROUTEWEAVER_XRAY_ASSET_DIR", dir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, err := ResolveAssetDirectoryForService(ctx, "x-ui.service", "/missing/xray")
	if err != nil || got != dir {
		t.Fatalf("explicit override result = %q, %v", got, err)
	}
}

func TestResolveAssetDirectoryForServiceRejectsSymlink(t *testing.T) {
	parent := t.TempDir()
	realDir := filepath.Join(parent, "real")
	linkDir := filepath.Join(parent, "link")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	t.Setenv("ROUTEWEAVER_XRAY_ASSET_DIR", linkDir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := ResolveAssetDirectoryForService(ctx, "x-ui.service", "/missing/xray"); err == nil || !strings.Contains(err.Error(), "real directory") {
		t.Fatalf("expected symlink rejection, got %v", err)
	}
}
