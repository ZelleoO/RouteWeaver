//go:build !linux

package deploy

import "errors"

func NewSystemdServiceController(unit string) (ServiceController, error) {
	return nil, errors.New("automatic Xray service management is currently supported only on Linux with systemd")
}

func validateActivationOwnership(string) error {
	return nil
}
