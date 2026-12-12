//go:build linux

package threexui

import (
	"bytes"
	"context"
	"errors"
	"io"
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
	output, err := boundedCommandOutput(settingsCtx, 64<<10, binary, "setting", "-show")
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
	sockets, err := boundedCommandOutput(socketCtx, 1<<20, "ss", "-H", "-ltnp")
	if err != nil {
		return LocalDiscovery{}, errors.New("could not verify the local 3x-ui listening address; install iproute2 and retry")
	}
	host, err := verifyLoopbackListener(string(sockets), port, pid)
	if err != nil {
		return LocalDiscovery{}, err
	}
	return LocalDiscovery{
		BaseURL: localPanelURL(host, port, basePath), Port: port,
		WebBasePath: basePath, BinaryPath: binary,
	}, nil
}

func findLocalXUIBinary(ctx context.Context) (string, error) {
	showCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	output, err := boundedCommandOutput(showCtx, 16<<10, "systemctl", "show", "x-ui.service", "--property=ExecStart", "--value")
	if err == nil {
		if binary := systemdExecPath(string(output)); binary != "" {
			if executableRegularFile(binary) {
				return binary, nil
			}
			return "", errors.New("the x-ui.service executable path is not a regular executable file")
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
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 && info.Mode().Perm()&0o111 != 0
}

func localXUIServicePID(ctx context.Context) (int, error) {
	pidCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	output, err := boundedCommandOutput(pidCtx, 256, "systemctl", "show", "x-ui.service", "--property=MainPID", "--value")
	if err != nil {
		return 0, errors.New("could not verify the x-ui.service process")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil || pid <= 1 {
		return 0, errors.New("x-ui.service is not running or its process identity is unavailable")
	}
	return pid, nil
}

func verifyLoopbackListener(output string, port uint16, expectedPID int) (string, error) {
	found := false
	selectedHost := ""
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
			return "", errors.New("3x-ui panel is not bound exclusively to a loopback address; automatic setup refused")
		}
		matches := listenerPIDPattern.FindAllStringSubmatch(fields[len(fields)-1], -1)
		if len(matches) == 0 {
			return "", errors.New("the loopback panel listener has no verifiable process owner; automatic setup refused")
		}
		for _, match := range matches {
			if len(match) != 2 || match[1] != strconv.Itoa(expectedPID) {
				return "", errors.New("the loopback panel listener is not exclusively owned by x-ui.service; automatic setup refused")
			}
		}
		if address.String() == "127.0.0.1" || selectedHost == "" {
			selectedHost = address.String()
		}
		found = true
	}
	if !found {
		return "", errors.New("no loopback listener for the configured 3x-ui panel port was found")
	}
	return selectedHost, nil
}

type boundedOutput struct {
	bytes.Buffer
	limit int
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errors.New("command output exceeds the safety limit")
	}
	return b.Buffer.Write(p)
}

func boundedCommandOutput(ctx context.Context, limit int, name string, args ...string) ([]byte, error) {
	output := &boundedOutput{limit: limit}
	command := exec.CommandContext(ctx, name, args...)
	command.Stdout = output
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}
