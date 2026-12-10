package deploy

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
)

func fixture(t *testing.T, routing string) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	result := aggregate.Result{Domains: map[string][]string{}, Prefixes: map[string][]string{}, CanPublish: true}
	site, ip := []byte("site"), []byte("ip")
	if _, err := aggregate.WriteArtifactsWithAssets(root, result, []byte(routing), site, ip); err != nil { t.Fatal(err) }
	config := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(config, []byte(`{"outbounds":[{"tag":"direct"},{"tag":"vpn"},{"tag":"block"}]}`), 0o640); err != nil { t.Fatal(err) }
	return root, config, t.TempDir()
}

func fakeXray(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" { t.Skip("fake executable test uses a POSIX shell") }
	path := filepath.Join(t.TempDir(), "xray")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n[ -f \"$XRAY_LOCATION_ASSET/geosite.dat\" ] || exit 4\n[ -f \"$XRAY_LOCATION_ASSET/geoip.dat\" ] || exit 5\nexit 0\n"), 0o750); err != nil { t.Fatal(err) }
	return path
}

func TestPrepareStagesAndValidatesWithoutChangingSourceConfig(t *testing.T) {
	root, config, _ := fixture(t, `{"routing":{"domainStrategy":"IPOnDemand","rules":[{"outboundTag":"vpn"}]}}`)
	before, err := os.ReadFile(config); if err != nil { t.Fatal(err) }
	stage := filepath.Join(t.TempDir(), "stage")
	if err := Prepare(root, config, fakeXray(t), stage); err != nil { t.Fatal(err) }
	after, err := os.ReadFile(config); if err != nil { t.Fatal(err) }
	if string(before) != string(after) { t.Fatal("source Xray config was modified") }
	for _, name := range []string{"config.json", "assets/geosite.dat", "assets/geoip.dat"} {
		if _, err := os.Stat(filepath.Join(stage, name)); err != nil { t.Fatalf("staged file %s missing: %v", name, err) }
	}
}

func TestPrepareRejectsMissingOutboundTag(t *testing.T) {
	root, config, _ := fixture(t, `{"routing":{"domainStrategy":"IPOnDemand","rules":[{"outboundTag":"missing"}]}}`)
	err := Prepare(root, config, fakeXray(t), filepath.Join(t.TempDir(), "stage"))
	if err == nil || !strings.Contains(err.Error(), "missing outbound tag") { t.Fatalf("expected missing outbound rejection, got %v", err) }
}

func TestPrepareRejectsExistingRoutingRules(t *testing.T) {
	root, config, _ := fixture(t, `{"routing":{"domainStrategy":"AsIs","rules":[{"type":"field","outboundTag":"direct"}]}}`)
	data, err := os.ReadFile(config); if err != nil { t.Fatal(err) }
	data = []byte(strings.TrimSuffix(string(data), "}") + `,"routing":{"rules":[{"outboundTag":"direct"}]}}`)
	if err := os.WriteFile(config, data, 0o640); err != nil { t.Fatal(err) }
	err = Prepare(root, config, fakeXray(t), filepath.Join(t.TempDir(), "stage"))
	if err == nil || !strings.Contains(err.Error(), "existing Xray routing rules") { t.Fatalf("expected existing rules rejection, got %v", err) }
}

func TestPrepareRejectsExistingStagingDirectory(t *testing.T) {
	root, config, _ := fixture(t, `{"routing":{"rules":[{"outboundTag":"vpn"}]}}`)
	stage := t.TempDir()
	if err := os.WriteFile(filepath.Join(stage, "keep"), []byte("keep"), 0o640); err != nil { t.Fatal(err) }
	if err := Prepare(root, config, fakeXray(t), stage); err == nil || !strings.Contains(err.Error(), "must not already exist") { t.Fatalf("expected existing staging directory rejection, got %v", err) }
	if _, err := os.Stat(filepath.Join(stage, "keep")); err != nil { t.Fatal("existing staging data was removed") }
}

func TestPrepareRejectsDuplicateOutboundTags(t *testing.T) {
	root, config, _ := fixture(t, `{"routing":{"rules":[{"outboundTag":"vpn"}]}}`)
	data, err := os.ReadFile(config)
	if err != nil { t.Fatal(err) }
	data = []byte(strings.Replace(string(data), `"tag":"vpn"`, `"tag":"vpn"},{"tag":"vpn"`, 1))
	if err := os.WriteFile(config, data, 0o640); err != nil { t.Fatal(err) }
	err = Prepare(root, config, fakeXray(t), filepath.Join(t.TempDir(), "stage"))
	if err == nil || !strings.Contains(err.Error(), "duplicate outbound tag") {
		t.Fatalf("expected duplicate outbound rejection, got %v", err)
	}
}

func TestPrepareCleansStageWhenXrayRejectsConfig(t *testing.T) {
	root, config, _ := fixture(t, `{"routing":{"rules":[{"outboundTag":"vpn"}]}}`)
	if runtime.GOOS == "windows" { t.Skip("fake executable test uses a POSIX shell") }
	xray := filepath.Join(t.TempDir(), "xray-fail")
	if err := os.WriteFile(xray, []byte("#!/bin/sh\necho invalid config >&2\nexit 9\n"), 0o750); err != nil { t.Fatal(err) }
	stage := filepath.Join(t.TempDir(), "stage")
	err := Prepare(root, config, xray, stage)
	if err == nil || !strings.Contains(err.Error(), "Xray rejected staged config") {
		t.Fatalf("expected Xray validation failure, got %v", err)
	}
	if _, statErr := os.Lstat(stage); !os.IsNotExist(statErr) {
		t.Fatalf("failed staging directory should be removed, stat error: %v", statErr)
	}
}
