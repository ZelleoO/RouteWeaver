//go:build !windows

package threexui

import "os"

func validateBackupDirectoryACL(string) error {
	return nil
}

func validateBackupFileACL(*os.File) error {
	return nil
}
