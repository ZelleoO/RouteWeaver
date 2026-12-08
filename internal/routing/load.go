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
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8",
		"169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/29",
		"192.0.0.8/32", "192.0.0.9/32", "192.0.0.10/32",
		"192.0.0.170/32", "192.0.0.171/32", "192.0.2.0/24",
		"192.52.193.0/24", "192.88.99.2/32", "192.168.0.0/16",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
		"224.0.0.0/4", "240.0.0.0/4", "255.255.255.255/32",
		"::/128", "::1/128", "64:ff9b::/96", "64:ff9b:1::/48",
		"100::/64", "100:0:0:1::/64", "2001::/32", "2001:1::1/128",
		"2001:1::2/128", "2001:1::3/128", "2001:2::/48",
		"2001:3::/32", "2001:20::/28", "2001:30::/28",
		"2001:db8::/32", "2002::/16", "3fff::/20", "5f00::/16",
		"fc00::/7", "fe80::/10", "ff00::/8",
	})
	if err != nil { return Policy{}, fmt.Errorf("built-in private networks: %w", err) }

	if p.BlockedDomains, p.BlockedPrefixes, err = readMixedSplit(filepath.Join(dir, "blocked.txt")); err != nil { return Policy{}, err }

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
