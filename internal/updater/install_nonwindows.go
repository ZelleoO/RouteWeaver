//go:build !windows

package updater

import "fmt"

func scheduleWindowsInstall(string, []byte, []byte) error {
	return fmt.Errorf("Windows self-update helper is unavailable on this platform")
}

func scheduleWindowsRollback(string) error {
	return fmt.Errorf("Windows self-update helper is unavailable on this platform")
}
