//go:build !windows

package threexui

func rejectBackupReparsePoint(string) error { return nil }
