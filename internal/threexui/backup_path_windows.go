//go:build windows

package threexui

import (
	"fmt"
	"syscall"
)

// rejectBackupReparsePoint checks the native Windows attribute because
// os.FileMode does not identify every junction or reparse-backed directory.
func rejectBackupReparsePoint(path string) error {
	attributes, err := syscall.GetFileAttributes(syscall.StringToUTF16Ptr(path))
	if err != nil {
		return err
	}
	const fileAttributeReparsePoint = 0x0400
	if attributes&fileAttributeReparsePoint != 0 {
		return fmt.Errorf("reparse point is not allowed")
	}
	return nil
}
