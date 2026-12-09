package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
)

// ValidateConfig validates an already-composed full Xray config against the
// GeoData assets from the verified RouteWeaver release. It does not modify the
// config, publish a staging directory, or contact a running Xray/3x-ui service.
func ValidateConfig(dataRoot, configPath, xrayBinary string) error {
	if err := aggregate.VerifyLatest(dataRoot); err != nil {
		return fmt.Errorf("verify RouteWeaver release: %w", err)
	}
	for label, path := range map[string]string{"Xray config": configPath, "Xray binary": xrayBinary} {
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s must be a regular non-symlink file", label)
		}
		if label == "Xray config" && info.Size() > 32<<20 {
			return errors.New("Xray config exceeds 32 MiB")
		}
	}
	configBytes, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("read Xray config: %w", err)
	}
	var configObject map[string]json.RawMessage
	if err := json.Unmarshal(configBytes, &configObject); err != nil || configObject == nil {
		return errors.New("Xray config must be a valid JSON object")
	}
	latestBytes, err := os.ReadFile(filepath.Join(dataRoot, "build", "latest.json"))
	if err != nil {
		return fmt.Errorf("read latest release pointer: %w", err)
	}
	var latest aggregate.LatestArtifact
	if err := json.Unmarshal(latestBytes, &latest); err != nil {
		return fmt.Errorf("decode latest release pointer: %w", err)
	}
	releaseDir := filepath.Clean(filepath.FromSlash(latest.ReleaseDir))
	if filepath.IsAbs(releaseDir) || releaseDir == "." || releaseDir == ".." ||
		strings.HasPrefix(releaseDir, ".."+string(filepath.Separator)) ||
		!strings.HasPrefix(releaseDir, "releases"+string(filepath.Separator)) {
		return errors.New("latest routing-data pointer contains an unsafe release directory")
	}
	releasePath := filepath.Join(dataRoot, "build", releaseDir)
	assetDir, err := os.MkdirTemp("", "routeweaver-xray-assets-*")
	if err != nil {
		return fmt.Errorf("create temporary Xray asset directory: %w", err)
	}
	defer os.RemoveAll(assetDir)
	for _, name := range []string{"geosite.dat", "geoip.dat"} {
		source := filepath.Join(releasePath, name)
		info, err := os.Lstat(source)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect %s: %w", name, err)
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s must be a regular non-symlink file", name)
		}
		if info.Size() > 512<<20 {
			return fmt.Errorf("%s exceeds 512 MiB", name)
		}
		data, err := os.ReadFile(source)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		if err := writeNew(filepath.Join(assetDir, name), data, 0o600); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, xrayBinary, "run", "-test", "-config", configPath)
	cmd.Env = make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "XRAY_LOCATION_ASSET=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "XRAY_LOCATION_ASSET="+assetDir)
	// Xray output is deliberately discarded: a full 3x-ui config may contain
	// client credentials, UUIDs, private keys, or other sensitive settings.
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("Xray preview validation timed out: %w", ctx.Err())
		}
		return errors.New("Xray rejected the 3x-ui preview; details were suppressed to protect configuration secrets")
	}
	return nil
}
