//go:build linux

package deploy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const maxSystemdEnvironmentBytes = 64 << 10

var assetSystemdUnitPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:-]*$`)

// ResolveAssetDirectoryForService prefers explicit operator overrides, then
// the environment of the actual systemd service, and finally the directory
// containing the supplied Xray executable. EnvironmentFiles are detected but
// deliberately fail closed until their syntax and path trust can be verified.
func ResolveAssetDirectoryForService(ctx context.Context, unit, xrayBinary string) (string, error) {
	if ctx == nil {
		return "", errors.New("asset discovery requires a context")
	}
	if !assetSystemdUnitPattern.MatchString(unit) || unit == "." || unit == ".." {
		return "", errors.New("invalid systemd unit name for Xray asset discovery")
	}
	for _, key := range []string{"ROUTEWEAVER_XRAY_ASSET_DIR", "XRAY_LOCATION_ASSET", "xray.location.asset", "XUI_BIN_FOLDER"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return validateAssetDirectory(value)
		}
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return "", errors.New("systemd is required to discover the Xray asset directory; set ROUTEWEAVER_XRAY_ASSET_DIR explicitly only after verifying the service configuration")
	}
	commandCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	command := exec.CommandContext(commandCtx, "systemctl", "show", unit, "--property=Environment", "--property=EnvironmentFiles")
	output := &boundedAssetOutput{limit: maxSystemdEnvironmentBytes}
	command.Stdout = output
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		return "", fmt.Errorf("could not inspect the %s service environment for Xray asset paths", unit)
	}
	environment, environmentFiles := parseSystemdEnvironmentProperties(output.String())
	if environmentFiles != "" && environmentFiles != "[]" {
		return "", errors.New("the systemd service uses EnvironmentFiles; automatic Xray asset discovery stops safely until those files can be validated")
	}
	if value := parseSystemdAssetDirectory(environment); value != "" {
		return validateAssetDirectory(value)
	}
	if strings.TrimSpace(xrayBinary) == "" || !filepath.IsAbs(xrayBinary) {
		return "", errors.New("Xray asset directory was not present in the service environment and the Xray executable path is not absolute")
	}
	return validateAssetDirectory(filepath.Dir(filepath.Clean(xrayBinary)))
}

func parseSystemdEnvironmentProperties(output string) (environment, environmentFiles string) {
	for _, line := range strings.Split(output, "\n") {
		name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch name {
		case "Environment":
			environment = value
		case "EnvironmentFiles":
			environmentFiles = strings.TrimSpace(value)
		}
	}
	return environment, environmentFiles
}

func validateAssetDirectory(value string) (string, error) {
	if !filepath.IsAbs(value) || filepath.Clean(value) != value || value == string(filepath.Separator) {
		return "", errors.New("discovered Xray asset directory must be an absolute, clean path")
	}
	info, err := os.Lstat(value)
	if err != nil {
		return "", fmt.Errorf("inspect discovered Xray asset directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", errors.New("discovered Xray asset directory must be a real directory, not a symlink")
	}
	return value, nil
}

func parseSystemdAssetDirectory(output string) string {
	for _, key := range []string{"XRAY_LOCATION_ASSET", "xray.location.asset", "XUI_BIN_FOLDER"} {
		for _, field := range strings.Fields(output) {
			field = strings.Trim(field, `"'`)
			name, value, ok := strings.Cut(field, "=")
			if !ok || name != key {
				continue
			}
			value = strings.Trim(value, `"'`)
			// systemctl may quote or escape values. Do not guess at paths with
			// whitespace or escape sequences; an operator override is safer.
			if strings.ContainsAny(value, `\\\"'`) || !filepath.IsAbs(value) || filepath.Clean(value) != value {
				continue
			}
			return value
		}
	}
	return ""
}

type boundedAssetOutput struct {
	bytes.Buffer
	limit int
}

func (b *boundedAssetOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errors.New("systemd environment output exceeds the safety limit")
	}
	return b.Buffer.Write(p)
}
