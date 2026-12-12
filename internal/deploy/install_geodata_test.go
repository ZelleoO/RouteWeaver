package deploy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
	"github.com/ZelleoO/RouteWeaver/internal/geodata"
)

func makeGeoDataRelease(t *testing.T) (string, []byte, []byte, aggregate.ArtifactManifest) {
	t.Helper()
	root := t.TempDir()
	site, ip := []byte("test geosite database"), []byte("test geoip database")
	result := aggregate.Result{
		Domains: map[string][]string{"force-vpn": {"example.org"}},
		Prefixes: map[string][]string{"private": {"10.0.0.0/8"}},
		CanPublish: true,
	}
	result.GeoSiteAlias = geodata.ResourceAlias(site)
	result.GeoIPAlias = geodata.ResourceAlias(ip)
	routing := []byte(`{"routing":{"rules":[{"domain":["ext:geosite_`+result.GeoSiteAlias+`.dat:ROUTEWEAVER_FORCE_VPN"],"ip":["ext:geoip_`+result.GeoIPAlias+`.dat:ROUTEWEAVER_PRIVATE"]}]}}`)
	written, err := aggregate.WriteArtifactsWithAssets(root, result, routing, site, ip)
	if err != nil { t.Fatal(err) }
	data, err := os.ReadFile(written.ManifestPath)
	if err != nil { t.Fatal(err) }
	var manifest aggregate.ArtifactManifest
	if err := json.Unmarshal(data, &manifest); err != nil { t.Fatal(err) }
	return root, site, ip, manifest
}

func TestInstallGeoDataInstallsImmutableVersionedFilesAndPreservesBuiltIns(t *testing.T) {
	root, site, ip, manifest := makeGeoDataRelease(t)
	assetDir := t.TempDir()
	stockSite, stockIP := []byte("stock geosite"), []byte("stock geoip")
	if err := os.WriteFile(filepath.Join(assetDir, "geosite.dat"), stockSite, 0o640); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(assetDir, "geoip.dat"), stockIP, 0o640); err != nil { t.Fatal(err) }
	files, err := InstallGeoData(root, assetDir)
	if err != nil { t.Fatal(err) }
	if len(files) != 2 { t.Fatalf("installed files = %#v", files) }
	for name, want := range map[string][]byte{
		"geosite_"+manifest.GeoSiteAlias+".dat": site,
		"geoip_"+manifest.GeoIPAlias+".dat": ip,
		"geosite.dat": stockSite,
		"geoip.dat": stockIP,
	} {
		got, err := os.ReadFile(filepath.Join(assetDir, name))
		if err != nil { t.Fatal(err) }
		if string(got) != string(want) { t.Fatalf("%s content changed: %q", name, got) }
	}
	if _, err := InstallGeoData(root, assetDir); err != nil {
		t.Fatalf("install should be idempotent for identical content: %v", err)
	}
}

func TestInstallGeoDataRefusesToOverwriteDifferentVersionedFile(t *testing.T) {
	root, _, _, manifest := makeGeoDataRelease(t)
	assetDir := t.TempDir()
	name := "geosite_"+manifest.GeoSiteAlias+".dat"
	if err := os.WriteFile(filepath.Join(assetDir, name), []byte("wrong content"), 0o640); err != nil { t.Fatal(err) }
	if _, err := InstallGeoData(root, assetDir); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("expected immutable file conflict, got %v", err)
	}
}

func TestInstallGeoDataRejectsSymlinkAssetDirectory(t *testing.T) {
	root, _, _, _ := makeGeoDataRelease(t)
	parent := t.TempDir()
	target := t.TempDir()
	link := filepath.Join(parent, "assets")
	if err := os.Symlink(target, link); err != nil { t.Skipf("symlink unavailable: %v", err) }
	if _, err := InstallGeoData(root, link); err == nil || !strings.Contains(err.Error(), "real directory") {
		t.Fatalf("expected symlink directory rejection, got %v", err)
	}
}
