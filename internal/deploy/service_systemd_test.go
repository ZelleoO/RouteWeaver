//go:build linux

package deploy

import "testing"

func TestNewSystemdServiceControllerValidatesUnitName(t *testing.T) {
	for _, unit := range []string{"xray.service", "xray@northbit.service", "my-xray.service"} {
		if _, err := NewSystemdServiceController(unit); err != nil {
			t.Errorf("valid unit %q rejected: %v", unit, err)
		}
	}
	for _, unit := range []string{"", "../xray.service", "xray service", "-xray", "xray;touch"} {
		if _, err := NewSystemdServiceController(unit); err == nil {
			t.Errorf("invalid unit %q accepted", unit)
		}
	}
}
