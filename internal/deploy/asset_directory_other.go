//go:build !linux

package deploy

import (
	"context"
	"errors"
)

// ResolveAssetDirectoryForService is Linux/systemd-specific. Other platforms
// retain the existing explicit-override/binary-directory behavior.
func ResolveAssetDirectoryForService(_ context.Context, _ string, xrayBinary string) (string, error) {
	if xrayBinary == "" {
		return "", errors.New("Xray executable path is required to resolve its asset directory")
	}
	return ResolveAssetDirectory(xrayBinary), nil
}
