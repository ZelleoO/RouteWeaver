package deploy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
	"github.com/ZelleoO/RouteWeaver/internal/geodata"
)

// ResolveAssetDirectory follows the Xray/3x-ui asset-directory overrides and
// falls back to the directory containing the supplied Xray binary.
func ResolveAssetDirectory(xrayBinary string) string {
	return resourceDirectory(xrayBinary)
}

// InstallGeoData installs only RouteWeaver's content-addressed custom files.
// It never replaces geosite.dat or geoip.dat and never overwrites an existing
// versioned resource with different content. Old aliases remain for rollback.
func InstallGeoData(dataRoot, assetDir string) ([]string, error) {
	if err := aggregate.VerifyLatest(dataRoot); err != nil {
		return nil, fmt.Errorf("verify routing-data release: %w", err)
	}
	info, err := os.Lstat(assetDir)
	if err != nil {
		return nil, fmt.Errorf("inspect Xray asset directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("Xray asset directory must be a real directory, not a symlink")
	}
	latestBytes, err := os.ReadFile(filepath.Join(dataRoot, "build", "latest.json"))
	if err != nil {
		return nil, fmt.Errorf("read latest routing-data pointer: %w", err)
	}
	var latest aggregate.LatestArtifact
	if err := json.Unmarshal(latestBytes, &latest); err != nil {
		return nil, fmt.Errorf("decode latest routing-data pointer: %w", err)
	}
	releaseDir := filepath.Join(dataRoot, "build", filepath.FromSlash(latest.ReleaseDir))
	manifest, err := readArtifactManifest(releaseDir)
	if err != nil {
		return nil, err
	}
	type resource struct {
		kind, alias, digest string
	}
	resources := []resource{
		{kind: "geosite", alias: manifest.GeoSiteAlias, digest: manifest.GeoSiteSHA256},
		{kind: "geoip", alias: manifest.GeoIPAlias, digest: manifest.GeoIPSHA256},
	}
	installed := make([]string, 0, 2)
	for _, item := range resources {
		if item.alias == "" {
			if item.digest != "" {
				return nil, fmt.Errorf("%s data has a digest but no external resource alias", item.kind)
			}
			continue
		}
		name, err := geodata.ResourceFileName(item.kind, item.alias)
		if err != nil {
			return nil, err
		}
		source := filepath.Join(releaseDir, item.kind+".dat")
		sourceInfo, err := os.Lstat(source)
		if err != nil {
			return nil, fmt.Errorf("inspect release %s: %w", source, err)
		}
		if sourceInfo.Mode()&os.ModeSymlink != 0 || !sourceInfo.Mode().IsRegular() || sourceInfo.Size() <= 0 || sourceInfo.Size() > 256<<20 {
			return nil, fmt.Errorf("release %s must be a non-empty regular file no larger than 256 MiB", item.kind)
		}
		data, err := os.ReadFile(source)
		if err != nil {
			return nil, fmt.Errorf("read release %s: %w", item.kind, err)
		}
		sum := sha256.Sum256(data)
		digest := hex.EncodeToString(sum[:])
		if digest != item.digest {
			return nil, fmt.Errorf("release %s digest does not match manifest", item.kind)
		}
		if geodata.ResourceAlias(data) != item.alias {
			return nil, fmt.Errorf("release %s content does not match its resource alias", item.kind)
		}
		destination := filepath.Join(assetDir, name)
		if err := installImmutableFile(assetDir, destination, data, digest); err != nil {
			return nil, fmt.Errorf("install %s: %w", name, err)
		}
		installed = append(installed, name)
	}
	return installed, nil
}

func installImmutableFile(dir, destination string, data []byte, expectedSHA256 string) error {
	if existing, err := os.Lstat(destination); err == nil {
		if existing.Mode()&os.ModeSymlink != 0 || !existing.Mode().IsRegular() {
			return errors.New("existing destination is not a regular file")
		}
		current, err := os.ReadFile(destination)
		if err != nil {
			return fmt.Errorf("read existing destination: %w", err)
		}
		sum := sha256.Sum256(current)
		if hex.EncodeToString(sum[:]) != expectedSHA256 {
			return errors.New("existing versioned resource has different content; refusing to overwrite")
		}
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect destination: %w", err)
	}
	temp, err := os.CreateTemp(dir, ".routeweaver-geodata-*")
	if err != nil {
		return fmt.Errorf("create temporary resource: %w", err)
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(0o640); err != nil {
		_ = temp.Close()
		return fmt.Errorf("set temporary resource permissions: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write temporary resource: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync temporary resource: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary resource: %w", err)
	}
	if err := os.Link(tempName, destination); err != nil {
		if os.IsExist(err) {
			return installImmutableFile(dir, destination, data, expectedSHA256)
		}
		return fmt.Errorf("publish immutable resource without overwrite: %w", err)
	}
	if directory, err := os.Open(dir); err == nil {
		_ = directory.Sync()
		_ = directory.Close()
	}
	return nil
}
