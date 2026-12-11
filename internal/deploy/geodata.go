package deploy

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
	"github.com/ZelleoO/RouteWeaver/internal/geodata"
)

func readArtifactManifest(releaseDir string) (aggregate.ArtifactManifest, error) {
	var manifest aggregate.ArtifactManifest
	data, err := os.ReadFile(filepath.Join(releaseDir, "manifest.json"))
	if err != nil { return manifest, fmt.Errorf("read routing-data manifest: %w", err) }
	if err := json.Unmarshal(data, &manifest); err != nil { return manifest, fmt.Errorf("decode routing-data manifest: %w", err) }
	return manifest, nil
}

func resourceDirectory(xrayBinary string) string {
	for _, key := range []string{"ROUTEWEAVER_XRAY_ASSET_DIR", "XRAY_LOCATION_ASSET", "xray.location.asset", "XUI_BIN_FOLDER"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" { return value }
	}
	return filepath.Dir(xrayBinary)
}

// stageGeoDataAssets preserves Xray's built-in GeoData and installs RouteWeaver
// data under separate content-addressed ext filenames.
func stageGeoDataAssets(releaseDir, assetsDir, sourceAssetDir string, manifest aggregate.ArtifactManifest) error {
	if manifest.GeoSiteAlias == "" && manifest.GeoIPAlias == "" {
		for _, name := range []string{"geosite.dat", "geoip.dat"} {
			source := filepath.Join(releaseDir, name)
			if _, err := os.Lstat(source); err == nil {
				if err := copyBoundedFile(source, filepath.Join(assetsDir, name), 512<<20, 0o640); err != nil { return fmt.Errorf("copy legacy %s: %w", name, err) }
			} else if !os.IsNotExist(err) { return fmt.Errorf("inspect legacy %s: %w", name, err) }
		}
		return nil
	}
	if err := copyBuiltInGeoData(sourceAssetDir, assetsDir); err != nil { return err }
	if manifest.GeoSiteAlias != "" {
		name, err := geodata.ResourceFileName("geosite", manifest.GeoSiteAlias)
		if err != nil { return err }
		if err := copyBoundedFile(filepath.Join(releaseDir, "geosite.dat"), filepath.Join(assetsDir, name), 256<<20, 0o640); err != nil {
			return fmt.Errorf("copy custom %s: %w", name, err)
		}
	}
	if manifest.GeoIPAlias != "" {
		name, err := geodata.ResourceFileName("geoip", manifest.GeoIPAlias)
		if err != nil { return err }
		if err := copyBoundedFile(filepath.Join(releaseDir, "geoip.dat"), filepath.Join(assetsDir, name), 256<<20, 0o640); err != nil {
			return fmt.Errorf("copy custom %s: %w", name, err)
		}
	}
	return nil
}

func copyBuiltInGeoData(sourceDir, assetsDir string) error {
	if strings.TrimSpace(sourceDir) == "" { return nil }
	info, err := os.Lstat(sourceDir)
	if os.IsNotExist(err) { return nil }
	if err != nil { return fmt.Errorf("inspect Xray resource directory: %w", err) }
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() { return fmt.Errorf("Xray resource directory is not a real directory") }
	for _, name := range []string{"geosite.dat", "geoip.dat"} {
		source := filepath.Join(sourceDir, name)
		fileInfo, err := os.Lstat(source)
		if os.IsNotExist(err) { continue }
		if err != nil { return fmt.Errorf("inspect built-in %s: %w", name, err) }
		if fileInfo.Mode()&os.ModeSymlink != 0 || !fileInfo.Mode().IsRegular() { return fmt.Errorf("built-in %s is not a regular file", name) }
		if err := copyBoundedFile(source, filepath.Join(assetsDir, name), 256<<20, 0o640); err != nil { return fmt.Errorf("copy built-in %s: %w", name, err) }
	}
	return nil
}
