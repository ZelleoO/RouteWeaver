package routing

import (
	"bufio"
	"fmt"
	"io"
	"net/netip"
	"strings"

	"golang.org/x/net/idna"
)

// ReadEntries reads a line-oriented list. Blank lines and comments are ignored.
func ReadEntries(r io.Reader) ([]string, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	var entries []string
	for line := 1; scanner.Scan(); line++ {
		value := strings.TrimSpace(scanner.Text())
		if value == "" || strings.HasPrefix(value, "#") {
			continue
		}
		if strings.ContainsAny(value, " \t") {
			return nil, fmt.Errorf("line %d: whitespace inside entry %q", line, value)
		}
		entries = append(entries, value)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read list: %w", err)
	}
	return entries, nil
}

func validateALabelRoundTrip(value string) error {
	for _, label := range strings.Split(value, ".") {
		if !strings.HasPrefix(label, "xn--") {
			continue
		}
		unicodeLabel, err := idna.Lookup.ToUnicode(label)
		if err != nil {
			return fmt.Errorf("invalid A-label %q: %w", label, err)
		}
		canonical, err := idna.Lookup.ToASCII(unicodeLabel)
		if err != nil || canonical != label {
			return fmt.Errorf("non-canonical A-label %q", label)
		}
	}
	return nil
}

// NormalizeDomain accepts a plain DNS name, not a URL, wildcard, port or IP.
func NormalizeDomain(input string) (string, error) {
	value := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(input)), ".")
	if value == "" || strings.Contains(value, "://") || strings.ContainsAny(value, "/*:@[]") {
		return "", fmt.Errorf("invalid domain %q", input)
	}
	if _, err := netip.ParseAddr(value); err == nil {
		return "", fmt.Errorf("IP address %q is not a domain", input)
	}
	if err := validateALabelRoundTrip(value); err != nil {
		return "", fmt.Errorf("invalid domain %q: %w", input, err)
	}
	ascii, err := idna.Lookup.ToASCII(value)
	if err != nil {
		return "", fmt.Errorf("invalid domain %q: %w", input, err)
	}
	value = strings.ToLower(ascii)
	if _, err := netip.ParseAddr(value); err == nil {
		return "", fmt.Errorf("IP address %q is not a domain", input)
	}
	if len(value) > 253 {
		return "", fmt.Errorf("domain is longer than 253 characters")
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) >= 4 && label[2:4] == "--" && !strings.HasPrefix(label, "xn--") {
			return "", fmt.Errorf("invalid IDNA hyphen placement in %q", input)
		}
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("invalid DNS label in %q", input)
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z') && !(ch >= '0' && ch <= '9') && ch != '-' {
				return "", fmt.Errorf("invalid character in domain %q", input)
			}
		}
	}
	return value, nil
}

// NormalizePrefix parses an IP address or CIDR and returns a masked prefix.
func NormalizePrefix(input string) (netip.Prefix, error) {
	value := strings.TrimSpace(input)
	if addr, err := netip.ParseAddr(value); err == nil {
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	prefix, err := netip.ParsePrefix(value)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("invalid IP/CIDR %q: %w", input, err)
	}
	return prefix.Masked(), nil
}
