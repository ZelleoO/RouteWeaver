package deploy

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
	"github.com/ZelleoO/RouteWeaver/internal/geodata"
)

func TestStageGeoDataAssetsPreservesBuiltInsAndInstallsCustomResources(t *testing.T) {
	sourceDir, releaseDir, assetsDir := t.TempDir(), t.TempDir(), t.TempDir()
	builtInSite, builtInIP := []byte("stock geosite"), []byte("stock geoip")
	customSite, customIP := []byte("routeweaver geosite"), []byte("routeweaver geoip")
	for name, data := range map[string][]byte{"geosite.dat": builtInSite, "geoip.dat": builtInIP} {
		if err := os.WriteFile(filepath.Join(sourceDir, name), data, 0o640); err != nil { t.Fatal(err) }
	}
	if err := os.WriteFile(filepath.Join(releaseDir, "geosite.dat"), customSite, 0o640); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(releaseDir, "geoip.dat"), customIP, 0o640); err != nil { t.Fatal(err) }
	manifest := aggregate.ArtifactManifest{GeoSiteAlias: geodata.ResourceAlias(customSite), GeoIPAlias: geodata.ResourceAlias(customIP)}
	if err := stageGeoDataAssets(releaseDir, assetsDir, sourceDir, manifest); err != nil { t.Fatal(err) }
	for name, want := range map[string][]byte{"geosite.dat": builtInSite, "geoip.dat": builtInIP} {
		got, err := os.ReadFile(filepath.Join(assetsDir, name)); if err != nil { t.Fatal(err) }
		if string(got) != string(want) { t.Fatalf("built-in %s was replaced: got %q", name, got) }
	}
	siteName, _ := geodata.ResourceFileName("geosite", manifest.GeoSiteAlias)
	ipName, _ := geodata.ResourceFileName("geoip", manifest.GeoIPAlias)
	for name, want := range map[string][]byte{siteName: customSite, ipName: customIP} {
		got, err := os.ReadFile(filepath.Join(assetsDir, name)); if err != nil { t.Fatal(err) }
		if string(got) != string(want) { t.Fatalf("custom %s mismatch: got %q", name, got) }
	}
}

func TestStageGeoDataAssetsKeepsLegacyStandardNames(t *testing.T) {
	releaseDir, assetsDir := t.TempDir(), t.TempDir()
	site, ip := []byte("legacy site"), []byte("legacy ip")
	if err := os.WriteFile(filepath.Join(releaseDir, "geosite.dat"), site, 0o640); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(releaseDir, "geoip.dat"), ip, 0o640); err != nil { t.Fatal(err) }
	if err := stageGeoDataAssets(releaseDir, assetsDir, "", aggregate.ArtifactManifest{}); err != nil { t.Fatal(err) }
	for name, want := range map[string][]byte{"geosite.dat": site, "geoip.dat": ip} {
		got, err := os.ReadFile(filepath.Join(assetsDir, name)); if err != nil { t.Fatal(err) }
		if string(got) != string(want) { t.Fatalf("legacy %s mismatch: got %q", name, got) }
	}
}
