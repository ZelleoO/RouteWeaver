package deploy

import (
	"os"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
)

func fixture(t *testing.T, routing string) (string, string, string) {
	t.Helper()
	return fixtureWithGeoData(t, routing, []byte("site"), []byte("ip"))
}

func fixtureWithGeoData(t *testing.T, routing string, site, ip []byte) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	result := aggregate.Result{Domains: map[string][]string{}, Prefixes: map[string][]string{}, CanPublish: true}
	if _, err := aggregate.WriteArtifactsWithAssets(root, result, []byte(routing), site, ip); err != nil { t.Fatal(err) }
	config := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(config, []byte(`{"outbounds":[{"tag":"direct"},{"tag":"vpn"},{"tag":"block"}]}`), 0o640); err != nil { t.Fatal(err) }
	return root, config, t.TempDir()
}

func fakeXray(t *testing.T) string {
	return fakeXrayWithAssets(t, "geosite.dat", "geoip.dat")
}

func fakeXrayWithAssets(t *testing.T, names ...string) string {
	t.Helper()
	if runtime.GOOS == "windows" { t.Skip("fake executable test uses a POSIX shell") }
	path := filepath.Join(t.TempDir(), "xray")
	script := "#!/bin/sh\n"
	for _, name := range names {
		script += "[ -f \"$XRAY_LOCATION_ASSET/" + name + "\" ] || exit 4\n"
	}
	script += "exit 0\n"
	if err := os.WriteFile(path, []byte(script), 0o750); err != nil { t.Fatal(err) }
	return path
}


func TestLatestReleaseDirectoryRejectsUnsafePaths(t *testing.T) {
	hash := strings.Repeat("a", 64)
	valid := aggregate.LatestArtifact{SchemaVersion: "1.0", SHA256: hash, ReleaseDir: "releases/" + hash}
	got, err := latestReleaseDirectory(valid)
	if err != nil || got != valid.ReleaseDir {
		t.Fatalf("valid content-addressed path rejected: got %q, err %v", got, err)
	}
	for _, path := range []string{"../outside", "releases/../../outside", "releases/" + strings.Repeat("g", 64)} {
		candidate := valid
		candidate.ReleaseDir = path
		if _, err := latestReleaseDirectory(candidate); err == nil {
			t.Errorf("unsafe release path %q was accepted", path)
		}
	}
	candidate := valid
	candidate.SHA256 = "../" + strings.Repeat("a", 61)
	if _, err := latestReleaseDirectory(candidate); err == nil {
		t.Fatal("malformed bundle hash was accepted")
	}
}

func TestPrepareStagesAndValidatesWithoutChangingSourceConfig(t *testing.T) {
	root, config, _ := fixture(t, `{"routing":{"domainStrategy":"IPOnDemand","rules":[{"outboundTag":"vpn"}]}}`)
	before, err := os.ReadFile(config); if err != nil { t.Fatal(err) }
	stage := filepath.Join(t.TempDir(), "stage")
	if err := Prepare(root, config, fakeXray(t), stage); err != nil { t.Fatal(err) }
	after, err := os.ReadFile(config); if err != nil { t.Fatal(err) }
	if string(before) != string(after) { t.Fatal("source Xray config was modified") }
	if runtime.GOOS != "windows" {
		stageInfo, err := os.Stat(stage)
		if err != nil { t.Fatal(err) }
		if stageInfo.Mode().Perm()&0o077 != 0 {
			t.Fatalf("staging directory is accessible by group/others: mode %04o", stageInfo.Mode().Perm())
		}
		configInfo, err := os.Stat(filepath.Join(stage, "config.json"))
		if err != nil { t.Fatal(err) }
		if configInfo.Mode().Perm()&0o077 != 0 {
			t.Fatalf("staged Xray config is accessible by group/others: mode %04o", configInfo.Mode().Perm())
		}
	}
	for _, name := range []string{"config.json", "assets/geosite.dat", "assets/geoip.dat"} {
		if _, err := os.Stat(filepath.Join(stage, name)); err != nil { t.Fatalf("staged file %s missing: %v", name, err) }
	}
}

func TestPrepareRejectsOversizedConfigBeforeReading(t *testing.T) {
	root, config, _ := fixture(t, `{"routing":{"rules":[{"outboundTag":"vpn"}]}}`)
	file, err := os.OpenFile(config, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil { t.Fatal(err) }
	if err := file.Truncate((32 << 20) + 1); err != nil { _ = file.Close(); t.Fatal(err) }
	if err := file.Close(); err != nil { t.Fatal(err) }
	err = Prepare(root, config, fakeXray(t), filepath.Join(t.TempDir(), "stage"))
	if err == nil || !strings.Contains(err.Error(), "exceeds 32 MiB") {
		t.Fatalf("expected oversized config rejection, got %v", err)
	}
}

func TestPrepareHandlesNullRoutingObject(t *testing.T) {
	root, config, _ := fixture(t, `{"routing":{"domainStrategy":"IPOnDemand","rules":[{"outboundTag":"vpn"}]}}`)
	if err := os.WriteFile(config, []byte(`{"outbounds":[{"tag":"direct"},{"tag":"vpn"},{"tag":"block"}],"routing":null}`), 0o640); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(t.TempDir(), "stage")
	if err := Prepare(root, config, fakeXray(t), stage); err != nil {
		t.Fatalf("Prepare should initialize a null routing object: %v", err)
	}
	staged, err := os.ReadFile(filepath.Join(stage, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(staged), `"rules"`) {
		t.Fatal("generated routing rules were not added to staged config")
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
	if err := os.WriteFile(xray, []byte("#!/bin/sh\necho sensitive-client-secret >&2\nexit 9\n"), 0o750); err != nil { t.Fatal(err) }
	stage := filepath.Join(t.TempDir(), "stage")
	err := Prepare(root, config, xray, stage)
	if err == nil || !strings.Contains(err.Error(), "Xray rejected staged config") {
		t.Fatalf("expected Xray validation failure, got %v", err)
	}
	if strings.Contains(err.Error(), "sensitive-client-secret") {
		t.Fatalf("Xray validator output leaked configuration data: %v", err)
	}
	if _, statErr := os.Lstat(stage); !os.IsNotExist(statErr) {
		t.Fatalf("failed staging directory should be removed, stat error: %v", statErr)
	}
}


func TestPrepareStagesIPOnlyGeoData(t *testing.T) {
	routing := `{"routing":{"domainStrategy":"IPOnDemand","rules":[{"ip":["geoip:ROUTEWEAVER_BLOCKED_IPV4"],"outboundTag":"vpn"}]}}`
	root, config, _ := fixtureWithGeoData(t, routing, nil, []byte("ip-only"))
	stage := filepath.Join(t.TempDir(), "stage")
	if err := Prepare(root, config, fakeXrayWithAssets(t, "geoip.dat"), stage); err != nil {
		t.Fatalf("IP-only staging failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stage, "assets", "geoip.dat")); err != nil {
		t.Fatalf("GeoIP asset missing from staging: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stage, "assets", "geosite.dat")); !os.IsNotExist(err) {
		t.Fatalf("unexpected GeoSite asset in IP-only staging: %v", err)
	}
}

func TestPrepareStagesGeoSiteOnlyGeoData(t *testing.T) {
	routing := `{"routing":{"domainStrategy":"IPOnDemand","rules":[{"domain":["geosite:ROUTEWEAVER_BLOCKED_DOMAINS"],"outboundTag":"vpn"}]}}`
	root, config, _ := fixtureWithGeoData(t, routing, []byte("site-only"), nil)
	stage := filepath.Join(t.TempDir(), "stage")
	if err := Prepare(root, config, fakeXrayWithAssets(t, "geosite.dat"), stage); err != nil {
		t.Fatalf("GeoSite-only staging failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stage, "assets", "geosite.dat")); err != nil {
		t.Fatalf("GeoSite asset missing from staging: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stage, "assets", "geoip.dat")); !os.IsNotExist(err) {
		t.Fatalf("unexpected GeoIP asset in GeoSite-only staging: %v", err)
	}
}

func TestValidateConfigUsesVerifiedGeoDataAndDoesNotModifyPreview(t *testing.T) {
	root, config, _ := fixture(t, `{"routing":{"rules":[{"outboundTag":"vpn"}]}}`)
	before, err := os.ReadFile(config)
	if err != nil { t.Fatal(err) }
	xray := fakeXray(t)
	if err := ValidateConfig(root, config, xray); err != nil { t.Fatalf("ValidateConfig failed: %v", err) }
	after, err := os.ReadFile(config)
	if err != nil { t.Fatal(err) }
	if string(before) != string(after) { t.Fatal("preview config was modified") }
}

func TestValidateConfigRejectsInvalidJSON(t *testing.T) {
	root, config, _ := fixture(t, `{"routing":{"rules":[{"outboundTag":"vpn"}]}}`)
	if err := os.WriteFile(config, []byte("not-json"), 0o600); err != nil { t.Fatal(err) }
	err := ValidateConfig(root, config, fakeXray(t))
	if err == nil || !strings.Contains(err.Error(), "valid JSON object") { t.Fatalf("expected invalid JSON rejection, got %v", err) }
}

func TestValidateConfigSuppressesXrayOutputOnFailure(t *testing.T) {
	if runtime.GOOS == "windows" { t.Skip("fake executable test uses a POSIX shell") }
	root, config, _ := fixture(t, `{"routing":{"rules":[{"outboundTag":"vpn"}]}}`)
	xray := filepath.Join(t.TempDir(), "xray-fail")
	if err := os.WriteFile(xray, []byte("#!/bin/sh\necho 'sensitive-client-secret' >&2\nexit 9\n"), 0o750); err != nil { t.Fatal(err) }
	err := ValidateConfig(root, config, xray)
	if err == nil || strings.Contains(err.Error(), "sensitive-client-secret") { t.Fatalf("expected sanitized validation error, got %v", err) }
}

func TestValidateConfigRejectsMissingRelease(t *testing.T) {
	err := ValidateConfig(t.TempDir(), filepath.Join(t.TempDir(), "config.json"), fakeXray(t))
	if err == nil || !strings.Contains(err.Error(), "verify RouteWeaver release") { t.Fatalf("expected missing release rejection, got %v", err) }
}


 
func TestPrepareMergesGeneratedDNSConfig(t *testing.T) {
	routing := `{"dns":{"tag":"routeweaver-dns","queryStrategy":"UseIP","servers":[{"address":"https://1.1.1.1/dns-query"}]},"routing":{"rules":[{"inboundTag":["routeweaver-dns"],"outboundTag":"vpn"}]}}`
	root, config, _ := fixture(t, routing)
	stage := filepath.Join(t.TempDir(), "stage")
	if err := Prepare(root, config, fakeXray(t), stage); err != nil { t.Fatalf("Prepare rejected generated DNS config: %v", err) }
	staged, err := os.ReadFile(filepath.Join(stage, "config.json"))
	if err != nil { t.Fatal(err) }
	var result struct { DNS struct { Tag string `json:"tag"` } `json:"dns"` }
	if err := json.Unmarshal(staged, &result); err != nil { t.Fatal(err) }
	if result.DNS.Tag != "routeweaver-dns" { t.Fatalf("staged DNS tag = %q", result.DNS.Tag) }
}

func TestPrepareRejectsGeneratedDNSTagCollisionWithInbound(t *testing.T) {
	routing := `{"dns":{"tag":"routeweaver-dns","servers":[{"address":"1.1.1.1"}]},"routing":{"rules":[{"inboundTag":["routeweaver-dns"],"outboundTag":"vpn"}]}}`
	root, config, _ := fixture(t, routing)
	if err := os.WriteFile(config, []byte(`{"inbounds":[{"tag":"routeweaver-dns"}],"outbounds":[{"tag":"direct"},{"tag":"vpn"},{"tag":"block"}]}`), 0o640); err != nil { t.Fatal(err) }
	err := Prepare(root, config, fakeXray(t), filepath.Join(t.TempDir(), "stage"))
	if err == nil || !strings.Contains(err.Error(), "collides with an existing Xray inbound tag") {
		t.Fatalf("expected DNS inbound tag collision rejection, got %v", err)
	}
}

func TestPrepareRejectsExistingDNSWithoutExplicitReplacement(t *testing.T) {
	routing := `{"dns":{"tag":"routeweaver-dns","servers":[{"address":"1.1.1.1"}]},"routing":{"rules":[{"inboundTag":["routeweaver-dns"],"outboundTag":"vpn"}]}}`
	root, config, _ := fixture(t, routing)
	if err := os.WriteFile(config, []byte(`{"dns":{"servers":[{"address":"9.9.9.9"}]},"outbounds":[{"tag":"direct"},{"tag":"vpn"},{"tag":"block"}]}`), 0o640); err != nil { t.Fatal(err) }
	err := Prepare(root, config, fakeXray(t), filepath.Join(t.TempDir(), "stage"))
	if err == nil || !strings.Contains(err.Error(), "refusing to replace existing Xray DNS config") {
		t.Fatalf("expected existing DNS replacement refusal, got %v", err)
	}
}
