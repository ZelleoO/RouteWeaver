//go:build linux

package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

func validateActivationOwnership(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect ownership of %s: %w", path, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("%s must be owned by the user running RouteWeaver", path)
	}
	return nil
}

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
	if !hasSystemdArgumentPair(execStart, "-config", configPath) {
		return errors.New("systemd ExecStart does not pass the managed config.json path to -config")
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

func hasSystemdArgumentPair(output, first, second string) bool {
	fields := strings.Fields(output)
	for i, field := range fields {
		index, value, ok := parseSystemdArg(field)
		if !ok || value != first {
			continue
		}
		for _, next := range fields[i+1:] {
			nextIndex, nextValue, ok := parseSystemdArg(next)
			if !ok {
				continue
			}
			if nextIndex == index+1 && nextValue == second {
				return true
			}
			break
		}
	}
	return false
}

func parseSystemdArg(field string) (int, string, bool) {
	field = strings.Trim(field, `{};,"'`)
	if !strings.HasPrefix(field, "argv[") {
		return 0, "", false
	}
	closeBracket := strings.Index(field, "]=")
	if closeBracket < 0 {
		return 0, "", false
	}
	index, err := strconv.Atoi(field[len("argv["):closeBracket])
	if err != nil {
		return 0, "", false
	}
	value := strings.Trim(field[closeBracket+2:], `{};,"'`)
	return index, value, true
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
