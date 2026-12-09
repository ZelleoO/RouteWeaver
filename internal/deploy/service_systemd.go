//go:build linux

package deploy

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
)

var systemdUnitPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:-]*//go:build linux

package deploy

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
)

var systemdUnitPattern = regexp.MustCompile()

type systemdServiceController struct {
	unit string
}

func NewSystemdServiceController(unit string) (ServiceController, error) {
	if !systemdUnitPattern.MatchString(unit) || unit == "." || unit == ".." {
		return nil, errors.New("invalid systemd unit name")
	}
	return &systemdServiceController{unit: unit}, nil
}

func (s *systemdServiceController) Stop(ctx context.Context) error {
	return s.run(ctx, "stop")
}

func (s *systemdServiceController) Start(ctx context.Context) error {
	return s.run(ctx, "start")
}

func (s *systemdServiceController) Health(ctx context.Context) error {
	if err := s.run(ctx, "is-active", "--quiet"); err != nil {
		return fmt.Errorf("systemd unit %s is not active", s.unit)
	}
	return nil
}

func (s *systemdServiceController) run(ctx context.Context, args ...string) error {
	commandArgs := append(args, s.unit)
	cmd := exec.CommandContext(ctx, "systemctl", commandArgs...)
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("systemctl %s %s failed", args[0], s.unit)
	}
	return nil
}
