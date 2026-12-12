//go:build !linux

package updater

import "fmt"

func validateBootstrapDestination(goos, destination string) error {
	return fmt.Errorf("first-install bootstrap currently supports Linux only")
}
