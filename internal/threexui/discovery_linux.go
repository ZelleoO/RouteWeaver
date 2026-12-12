//go:build linux

package threexui

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var listenerPIDPattern = regexp.MustCompile(`pid=([0-9]+)`)

func DiscoverLocal(ctx context.Context) (LocalDiscovery, error) {
	if ctx == nil {
		return LocalDiscovery{}, errors.New("3x-ui discovery requires a context")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return LocalDiscovery{}, errors.New("systemd is required for safe local 3x-ui discovery")
	}
	binary, err := findLocalXUIBinary(ctx)
	if err != nil {
		return LocalDiscovery{}, err
	}
	settingsCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(settingsCtx, binary, "setting", "-show").Output()
	if err != nil {
		return LocalDiscovery{}, errors.New("could not read local 3x-ui settings using its read-only settings command")
	}
	if err := validateLocalSettingsOutput(string(output)); err != nil {
		return LocalDiscovery{}, err
	}
	port, basePath, err := parseLocalSettings(string(output))
	if err != nil {
		return LocalDiscovery{}, err
	}
	pid, err := localXUIServicePID(ctx)
	if err != nil {
		return LocalDiscovery{}, err
	}
	socketCtx, socketCancel := context.WithTimeout(ctx, 8*time.Second)
	defer socketCancel()
	sockets, err := exec.CommandContext(socketCtx, "ss", "-H", "-ltnp").Output()
	if err != nil {
		return LocalDiscovery{}, errors.New("could not verify the local 3x-ui listening address; install iproute2 and retry")
	}
	if err := verifyLoopbackListener(string(sockets), port, pid); err != nil {
		return LocalDiscovery{}, err
	}
	return LocalDiscovery{
		BaseURL: localPanelURL(port, basePath), Port: port,
		WebBasePath: basePath, BinaryPath: binary,
	}, nil
}

func findLocalXUIBinary(ctx context.Context) (string, error) {
	showCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	output, err := exec.CommandContext(showCtx, "systemctl", "show", "x-ui.service", "--property=ExecStart", "--value").Output()
	if err == nil {
		if binary := systemdExecPath(string(output)); binary != "" && executableRegularFile(binary) {
			return binary, nil
		}
	}
	if binary, lookErr := exec.LookPath("x-ui"); lookErr == nil {
		if absolute, absErr := exec.LookPath(binary); absErr == nil && executableRegularFile(absolute) {
			return absolute, nil
		}
	}
	return "", errors.New("could not locate the executable used by the x-ui.service; refusing to guess an installation path")
}

func systemdExecPath(value string) string {
	marker := "path="
	index := strings.Index(value, marker)
	if index < 0 {
		return ""
	}
	value = value[index+len(marker):]
	if end := strings.IndexAny(value, " ;}\t\r\n"); end >= 0 {
		value = value[:end]
	}
	if !strings.HasPrefix(value, "/") {
		return ""
	}
	return value
}

func executableRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

func localXUIServicePID(ctx context.Context) (int, error) {
	pidCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	output, err := exec.CommandContext(pidCtx, "systemctl", "show", "x-ui.service", "--property=MainPID", "--value").Output()
	if err != nil {
		return 0, errors.New("could not verify the x-ui.service process")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil || pid <= 1 {
		return 0, errors.New("x-ui.service is not running or its process identity is unavailable")
	}
	return pid, nil
}

func verifyLoopbackListener(output string, port uint16, expectedPID int) error {
	found := false
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		host, portText, err := net.SplitHostPort(fields[3])
		if err != nil {
			continue
		}
		listenerPort, err := strconv.Atoi(portText)
		if err != nil || listenerPort != int(port) {
			continue
		}
		address, err := netip.ParseAddr(strings.Trim(host, "[]"))
		if err != nil || !address.IsLoopback() {
			return errors.New("3x-ui panel is not bound exclusively to a loopback address; automatic setup refused")
		}
		matches := listenerPIDPattern.FindAllStringSubmatch(fields[len(fields)-1], -1)
		owned := false
		for _, match := range matches {
			if len(match) == 2 && match[1] == strconv.Itoa(expectedPID) {
				owned = true
			}
		}
		if !owned {
			return errors.New("the loopback panel listener could not be tied to x-ui.service; automatic setup refused")
		}
		found = true
	}
	if !found {
		return errors.New("no loopback listener for the configured 3x-ui panel port was found")
	}
	return nil
}
