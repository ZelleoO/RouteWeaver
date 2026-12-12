package threexui

import (
	"bufio"
	"errors"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// LocalDiscovery contains only the non-secret connection details needed to
// reach a locally installed 3x-ui panel. WebBasePath is sensitive and must
// never be printed or logged.
type LocalDiscovery struct {
	BaseURL     string
		Port        uint16
		WebBasePath string
		BinaryPath  string
}

func parseLocalSettings(output string) (uint16, string, error) {
	scanner := bufio.NewScanner(strings.NewReader(output))
	scanner.Buffer(make([]byte, 1024), 64<<10)
	var portText, basePath string
	var portSeen, pathSeen bool
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		separator := strings.IndexAny(line, ":=")
		if separator <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:separator]))
		value := strings.Trim(strings.TrimSpace(line[separator+1:]), "\"'")
		switch key {
		case "port":
			if portSeen && portText != value {
				return 0, "", errors.New("3x-ui settings contain conflicting panel ports")
			}
			portText, portSeen = value, true
		case "webbasepath":
			if pathSeen && basePath != value {
				return 0, "", errors.New("3x-ui settings contain conflicting panel paths")
			}
			basePath, pathSeen = value, true
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, "", errors.New("could not safely read 3x-ui settings")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return 0, "", errors.New("3x-ui panel port is missing or invalid")
	}
	normalized, err := normalizeWebBasePath(basePath)
	if err != nil {
		return 0, "", err
	}
	return uint16(port), normalized, nil
}

func normalizeWebBasePath(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "/", nil
	}
	if len(value) > 512 || strings.ContainsAny(value, "?#\\%") {
		return "", errors.New("3x-ui web base path is unsafe")
	}
	if !strings.HasPrefix(value, "/") {
		value = "/" + value
	}
	if strings.HasPrefix(value, "//") || strings.Contains(value, "//") {
		return "", errors.New("3x-ui web base path is unsafe")
	}
	trimmed := strings.TrimSuffix(value, "/")
	if trimmed == "" {
		return "/", nil
	}
	for _, segment := range strings.Split(strings.TrimPrefix(trimmed, "/"), "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", errors.New("3x-ui web base path is unsafe")
		}
	}
	if path.Clean(trimmed) != trimmed {
		return "", errors.New("3x-ui web base path is unsafe")
	}
	return trimmed + "/", nil
}

func localPanelURL(host string, port uint16, basePath string) string {
	return (&url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(int(port))), Path: basePath}).String()
}

func validateLocalSettingsOutput(output string) error {
	if len(output) > 64<<10 {
		return errors.New("3x-ui settings output exceeds the safety limit")
	}
	return nil
}
