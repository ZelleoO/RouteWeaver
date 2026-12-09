//go:build !windows

package updater

import (
	"context"
	"fmt"
	"net/http"
)

func installWindowsExecutable(_ context.Context, _ string, _ string, _ string, _ string, _ *http.Client) error {
	return fmt.Errorf("Windows self-update can only be executed by a Windows build")
}

func rollbackWindowsExecutable(_ string) error { return fmt.Errorf("Windows rollback can only be executed by a Windows build") }
