//go:build linux

package deploy

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var systemdUnitPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:-]*$`)

type systemdServiceController struct {
	unit string
}

func NewSystemdServiceController(unit string) (ServiceController, error) {
	if !systemdUnitPattern.MatchString(unit) || unit == "." || unit == ".." {
		return nil, errors.New("invalid systemd unit name")
	}
	return &systemdServiceController{unit: unit}, nil
}

func (s *systemdServiceController) VerifyPaths(ctx context.Context, activeDir, xrayBinary string) error {
	activeDir, err := filepath.Abs(activeDir)
	if err != nil {
		return fmt.Errorf("resolve managed Xray directory: %w", err)
	}
	activeDir = filepath.Clean(activeDir)
	configPath := filepath.Join(activeDir, "config.json")
	assetsPath := filepath.Join(activeDir, "assets")
	xrayBinary, err = filepath.Abs(xrayBinary)
	if err != nil {
		return fmt.Errorf("resolve Xray executable: %w", err)
	}
	xrayBinary = filepath.Clean(xrayBinary)

	execStart, err := s.showProperty(ctx, "ExecStart")
	if err != nil {
		return err
	}
	if !hasSystemdField(execStart, "path="+xrayBinary) {
		return errors.New("systemd ExecStart does not use the exact Xray executable passed for validation")
	}
	if !hasSystemdField(execStart, configPath) {
		return errors.New("systemd ExecStart does not reference the managed config.json path")
	}
	environment, err := s.showProperty(ctx, "Environment")
	if err != nil {
		return err
	}
	if !hasSystemdField(environment, "XRAY_LOCATION_ASSET="+assetsPath) {
		return errors.New("systemd Environment does not set XRAY_LOCATION_ASSET to the managed assets path")
	}
	return nil
}

func hasSystemdField(output, expected string) bool {
	for _, field := range strings.Fields(output) {
		field = strings.Trim(field, `"'`)
		if field == expected {
			return true
		}
	}
	return false
}

func (s *systemdServiceController) showProperty(ctx context.Context, property string) (string, error) {
	cmd := exec.CommandContext(ctx, "systemctl", "show", "--property="+property, "--value", s.unit)
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("read systemd %s property for %s", property, s.unit)
	}
	return string(output), nil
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
