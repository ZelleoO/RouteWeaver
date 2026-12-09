package deploy

import (
	"fmt"
	"io"
	"os"
)

// copyBoundedFile copies a verified regular file without loading it into memory.
// It checks the source again after opening it and rejects size changes observed
// while copying. The destination must not already exist.
func copyBoundedFile(source, destination string, maxSize int64, mode os.FileMode) error {
	info, err := os.Lstat(source)
	if err != nil {
		return fmt.Errorf("inspect source file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("source must be a regular non-symlink file")
	}
	if info.Size() > maxSize {
		return fmt.Errorf("source exceeds %d-byte limit", maxSize)
	}

	input, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("open source file: %w", err)
	}
	defer input.Close()

	openedInfo, err := input.Stat()
	if err != nil {
		return fmt.Errorf("stat opened source file: %w", err)
	}
	if !openedInfo.Mode().IsRegular() || !os.SameFile(info, openedInfo) {
		return fmt.Errorf("source changed while it was being opened")
	}
	if openedInfo.Size() > maxSize {
		return fmt.Errorf("source exceeds %d-byte limit", maxSize)
	}

	output, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("create destination file: %w", err)
	}
	complete := false
	defer func() {
		_ = output.Close()
		if !complete {
			_ = os.Remove(destination)
		}
	}()

	written, err := io.Copy(output, io.LimitReader(input, maxSize+1))
	if err != nil {
		return fmt.Errorf("copy source file: %w", err)
	}
	if written > maxSize {
		return fmt.Errorf("source grew beyond %d-byte limit while copying", maxSize)
	}
	if written != openedInfo.Size() {
		return fmt.Errorf("source size changed while copying: expected %d bytes, copied %d", openedInfo.Size(), written)
	}
	if err := output.Sync(); err != nil {
		return fmt.Errorf("sync destination file: %w", err)
	}
	if err := output.Close(); err != nil {
		return fmt.Errorf("close destination file: %w", err)
	}
	complete = true
	return nil
}
