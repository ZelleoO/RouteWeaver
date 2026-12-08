package routing

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
)

// LoadOverrides loads all documented local override files from config/overrides.
// Missing files are errors: silently skipping a list could change routing behavior.
func LoadOverrides(root string) (Policy, error) {
	dir := filepath.Join(root, "config", "overrides")
	var p Policy
	var err error

	p.PrivatePrefixes, err = parsePrefixes([]string{
		"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
		"127.0.0.0/8", "169.254.0.0/16", "::1/128", "fc00::/7", "fe80::/10",
	})
	if err != nil { return Policy{}, fmt.Errorf("built-in private networks: %w", err) }

	if p.BlockedDomains, err = readDomains(filepath.Join(dir, "blocked.txt")); err != nil { return Policy{}, err }
	blockedIPs, err := readMixed(filepath.Join(dir, "blocked.txt"))
	if err != nil { return Policy{}, err }
	p.BlockedPrefixes = blockedIPs

	if p.GeoBlockedDomains, err = readDomains(filepath.Join(dir, "blocked-domains.txt")); err != nil { return Policy{}, err }
	if p.GeoBlockedPrefixes, err = readFamilyPrefixes(filepath.Join(dir, "blocked-ipv4.txt"), filepath.Join(dir, "blocked-ipv6.txt")); err != nil { return Policy{}, err }

	if p.ForceVPNDomains, p.ForceVPNPrefixes, err = readMixedSplit(filepath.Join(dir, "force-vpn.txt")); err != nil { return Policy{}, err }
	if p.ForceDirectDomains, p.ForceDirectPrefixes, err = readMixedSplit(filepath.Join(dir, "force-direct.txt")); err != nil { return Policy{}, err }
	return p, nil
}

func readEntriesFile(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil { return nil, fmt.Errorf("%s: %w", path, err) }
	defer f.Close()
	entries, err := ReadEntries(f)
	if err != nil { return nil, fmt.Errorf("%s: %w", path, err) }
	return entries, nil
}

func readDomains(path string) ([]string, error) {
	entries, err := readEntriesFile(path)
	if err != nil { return nil, err }
	out := make([]string, 0, len(entries))
	for i, entry := range entries {
		value, err := NormalizeDomain(entry)
		if err != nil { return nil, fmt.Errorf("%s: entry %d: %w", path, i+1, err) }
		out = append(out, value)
	}
	return out, nil
}

func readMixed(path string) ([]netip.Prefix, error) {
	_, prefixes, err := readMixedSplit(path)
	return prefixes, err
}

func readMixedSplit(path string) ([]string, []netip.Prefix, error) {
	entries, err := readEntriesFile(path)
	if err != nil { return nil, nil, err }
	var domains []string
	var prefixes []netip.Prefix
	for i, entry := range entries {
		if domain, err := NormalizeDomain(entry); err == nil {
			domains = append(domains, domain)
			continue
		}
		prefix, err := NormalizePrefix(entry)
		if err != nil { return nil, nil, fmt.Errorf("%s: entry %d: expected domain, IP or CIDR: %w", path, i+1, err) }
		prefixes = append(prefixes, prefix)
	}
	return domains, prefixes, nil
}

func readFamilyPrefixes(ipv4Path, ipv6Path string) ([]netip.Prefix, error) {
	var result []netip.Prefix
	for _, item := range []struct{path string; ipv6 bool}{{ipv4Path, false}, {ipv6Path, true}} {
		entries, err := readEntriesFile(item.path)
		if err != nil { return nil, err }
		for i, entry := range entries {
			prefix, err := NormalizePrefix(entry)
			if err != nil { return nil, fmt.Errorf("%s: entry %d: %w", item.path, i+1, err) }
			if prefix.Addr().Is6() != item.ipv6 {
				return nil, fmt.Errorf("%s: entry %d has wrong IP family", item.path, i+1)
			}
			result = append(result, prefix)
		}
	}
	return result, nil
}

func parsePrefixes(values []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		prefix, err := NormalizePrefix(value)
		if err != nil { return nil, err }
		out = append(out, prefix)
	}
	return out, nil
}
