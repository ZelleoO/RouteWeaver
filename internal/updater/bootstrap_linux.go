//go:build linux

package updater

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const defaultBootstrapDestination = "/usr/local/bin/routeweaver"

// validateBootstrapDestination deliberately limits the privileged first
// install to the standard root-owned path. This avoids a caller-controlled,
// writable parent directory racing the path-based atomic publication.
func validateBootstrapDestination(goos, destination string) error {
	if goos != "linux" {
		return fmt.Errorf("first-install bootstrap currently supports Linux only")
	}
	if filepath.Clean(destination) != defaultBootstrapDestination || destination != defaultBootstrapDestination {
		return fmt.Errorf("first-install bootstrap destination is fixed at %s", defaultBootstrapDestination)
	}

	current := string(filepath.Separator)
	for _, component := range strings.Split(strings.TrimPrefix(filepath.Dir(destination), current), current) {
		if component == "" {
			continue
		}
		current = filepath.Join(current, component)
		info, err := os.Lstat(current)
		if err != nil {
			return fmt.Errorf("inspect trusted bootstrap directory %s: %w", current, err)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("bootstrap path contains a non-directory or symlink: %s", current)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 || info.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("bootstrap directory is not root-owned and protected from group/other writes: %s", current)
		}
	}
	return nil
}
