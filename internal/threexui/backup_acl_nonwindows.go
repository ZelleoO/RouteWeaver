//go:build !windows

package threexui

import "os"

func validateBackupFileACL(*os.File) error {
	return nil
}
