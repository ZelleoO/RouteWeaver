//go:build !windows

package updaterhelper

import "errors"

func Run([]string) error { return errors.New("the update helper is available only on Windows") }
func Start(string, string, string, string, int) error { return errors.New("the update helper is available only on Windows") }

func RunRollback(_ []string) error { return errors.New("Windows helper rollback is available only on Windows") }
func StartRollback(_, _, _ string, _ int) error { return errors.New("Windows helper rollback is available only on Windows") }
