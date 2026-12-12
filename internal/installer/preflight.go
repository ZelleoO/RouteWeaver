package installer

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const maxOSReleaseBytes = 16 << 10

type ToolCheck struct {
	Name  string `json:"name"`
	Found bool   `json:"found"`
}

type PreflightReport struct {
	Distribution string      `json:"distribution"`
	Version      string      `json:"version"`
	Architecture string      `json:"architecture"`
	InitSystem   string      `json:"init_system"`
	Tools        []ToolCheck `json:"tools"`
	Supported    bool        `json:"supported"`
	Blockers     []string    `json:"blockers"`
}

// InspectHost performs read-only checks only. root is injectable for tests;
// production callers pass "/". No command is executed and no host state is changed.
func InspectHost(root string, goos, goarch string, systemdActive bool, lookPath func(string) (string, error)) (PreflightReport, error) {
	if root == "" || !filepath.IsAbs(root) {
		return PreflightReport{}, errors.New("host root must be an absolute path")
	}
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	if lookPath == nil {
		return PreflightReport{}, errors.New("tool lookup function is required")
	}

	report := PreflightReport{Architecture: goarch, InitSystem: "unknown", Supported: true}
	releasePath, err := resolveOSReleasePath(root)
	if err != nil {
		return PreflightReport{}, err
	}
	data, err := os.ReadFile(releasePath)
	if err != nil {
		return PreflightReport{}, fmt.Errorf("read operating system identity: %w", err)
	}
	if len(data) > maxOSReleaseBytes {
		return PreflightReport{}, errors.New("os-release exceeds the 16 KiB safety limit")
	}
	values, err := parseOSRelease(string(data))
	if err != nil {
		return PreflightReport{}, err
	}
	report.Distribution = values["ID"]
	report.Version = values["VERSION_ID"]

	if goos != "linux" {
		report.Blockers = append(report.Blockers, "Linux is required")
	}
	if report.Distribution != "ubuntu" {
		report.Blockers = append(report.Blockers, "Ubuntu is required")
	}
	if report.Version != "24.04" {
		report.Blockers = append(report.Blockers, "Ubuntu 24.04 LTS is the only supported release in this installer milestone")
	}
	if goarch != "amd64" && goarch != "arm64" {
		report.Blockers = append(report.Blockers, "only amd64 and arm64 are supported")
	}

	if systemdActive {
		report.InitSystem = "systemd"
	} else {
		report.Blockers = append(report.Blockers, "an active systemd runtime is required")
	}
	for _, name := range []string{"systemctl", "ss"} {
		_, lookupErr := lookPath(name)
		report.Tools = append(report.Tools, ToolCheck{Name: name, Found: lookupErr == nil})
		if lookupErr != nil {
			report.Blockers = append(report.Blockers, "required tool is missing: "+name)
		}
	}
	report.Supported = len(report.Blockers) == 0
	return report, nil
}

// resolveOSReleasePath accepts a regular /etc/os-release or Ubuntu's standard
// relative symlink to /usr/lib/os-release. Other symlink targets fail closed.
func resolveOSReleasePath(root string) (string, error) {
	etcPath := filepath.Join(root, "etc", "os-release")
	info, err := os.Lstat(etcPath)
	if err != nil {
		return "", fmt.Errorf("inspect operating system identity: %w", err)
	}
	if info.Mode().IsRegular() {
		if info.Size() > maxOSReleaseBytes {
			return "", errors.New("os-release exceeds the 16 KiB safety limit")
		}
		return etcPath, nil
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return "", errors.New("os-release must be a regular file or Ubuntu's standard relative symlink")
	}
	target, err := os.Readlink(etcPath)
	if err != nil {
		return "", fmt.Errorf("read os-release symlink: %w", err)
	}
	normalizedTarget := path.Clean(strings.ReplaceAll(target, "\\", "/"))
	if normalizedTarget != "../usr/lib/os-release" || filepath.IsAbs(target) {
		return "", errors.New("os-release symlink target is not the supported ../usr/lib/os-release path")
	}
	resolved := filepath.Join(root, "usr", "lib", "os-release")
	targetInfo, err := os.Lstat(resolved)
	if err != nil {
		return "", fmt.Errorf("inspect resolved os-release: %w", err)
	}
	if !targetInfo.Mode().IsRegular() || targetInfo.Size() > maxOSReleaseBytes {
		return "", errors.New("resolved os-release must be a regular file no larger than 16 KiB")
	}
	return resolved, nil
}

// SystemdRuntimeActive verifies both the PID 1 identity and systemd runtime
// marker. Merely having a systemd executable installed is not sufficient.
func SystemdRuntimeActive(procRoot, runRoot string) bool {
	comm, err := os.ReadFile(filepath.Join(procRoot, "1", "comm"))
	if err != nil || strings.TrimSpace(string(comm)) != "systemd" {
		return false
	}
	info, err := os.Stat(filepath.Join(runRoot, "systemd", "system"))
	return err == nil && info.IsDir()
}

func parseOSRelease(content string) (map[string]string, error) {
	if len(content) > maxOSReleaseBytes {
		return nil, errors.New("os-release exceeds the 16 KiB safety limit")
	}
	values := make(map[string]string)
	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 1024), maxOSReleaseBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || key == "" {
			continue
		}
		for _, r := range key {
			if !(r == '_' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
				return nil, errors.New("os-release contains an invalid key")
			}
		}
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, "`") {
			return nil, errors.New("os-release contains unsupported command substitution syntax")
		}
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			decoded, err := strconv.Unquote(value)
			if err != nil {
				return nil, errors.New("os-release contains an invalid quoted value")
			}
			value = decoded
		} else if len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'' {
			value = value[1 : len(value)-1]
		}
		values[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, errors.New("could not safely parse os-release")
	}
	return values, nil
}
