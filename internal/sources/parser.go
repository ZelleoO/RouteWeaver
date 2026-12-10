package sources

import (
	"bufio"
	"fmt"
	"io"
	"net/netip"
	"sort"
	"strings"

	"github.com/ZelleoO/RouteWeaver/internal/routing"
)

type ParsedList struct {
	Domains  []string
	Prefixes []netip.Prefix
	Stats    ParseStats
}

type ParseStats struct {
	InputEntries  int
	UniqueEntries int
	Duplicates    int
}

type lineEntry struct {
	Number int
	Value  string
}

// ParseDomainList parses one domain per line, normalizes values and removes duplicates.
func ParseDomainList(reader io.Reader) (ParsedList, error) {
	entries, err := readLines(reader)
	if err != nil {
		return ParsedList{}, err
	}
	result := ParsedList{}
	seen := make(map[string]struct{}, len(entries))
	for _, item := range entries {
		domain, err := routing.NormalizeDomain(item.Value)
		if err != nil {
			return ParsedList{}, fmt.Errorf("line %d: %w", item.Number, err)
		}
		result.Stats.InputEntries++
		if _, exists := seen[domain]; exists {
			result.Stats.Duplicates++
			continue
		}
		seen[domain] = struct{}{}
		result.Domains = append(result.Domains, domain)
	}
	sort.Strings(result.Domains)
	result.Stats.UniqueEntries = len(result.Domains)
	return result, nil
}

// ParseIPList parses one IP address or CIDR per line.
func ParseIPList(reader io.Reader) (ParsedList, error) {
	entries, err := readLines(reader)
	if err != nil {
		return ParsedList{}, err
	}
	result := ParsedList{}
	seen := make(map[string]struct{}, len(entries))
	for _, item := range entries {
		prefix, err := routing.NormalizePrefix(item.Value)
		if err != nil {
			return ParsedList{}, fmt.Errorf("line %d: %w", item.Number, err)
		}
		value := prefix.String()
		result.Stats.InputEntries++
		if _, exists := seen[value]; exists {
			result.Stats.Duplicates++
			continue
		}
		seen[value] = struct{}{}
		result.Prefixes = append(result.Prefixes, prefix)
	}
	sort.Slice(result.Prefixes, func(i, j int) bool {
		return result.Prefixes[i].String() < result.Prefixes[j].String()
	})
	result.Stats.UniqueEntries = len(result.Prefixes)
	return result, nil
}

// ParseMixedList accepts domain names, IP addresses and CIDR prefixes.
func ParseMixedList(reader io.Reader) (ParsedList, error) {
	entries, err := readLines(reader)
	if err != nil {
		return ParsedList{}, err
	}
	result := ParsedList{}
	seenDomains := make(map[string]struct{})
	seenPrefixes := make(map[string]struct{})
	for _, item := range entries {
		result.Stats.InputEntries++
		if domain, err := routing.NormalizeDomain(item.Value); err == nil {
			if _, exists := seenDomains[domain]; exists {
				result.Stats.Duplicates++
				continue
			}
			seenDomains[domain] = struct{}{}
			result.Domains = append(result.Domains, domain)
			continue
		}
		prefix, err := routing.NormalizePrefix(item.Value)
		if err != nil {
			return ParsedList{}, fmt.Errorf("line %d: entry is neither a valid domain nor IP/CIDR: %q", item.Number, item.Value)
		}
		value := prefix.String()
		if _, exists := seenPrefixes[value]; exists {
			result.Stats.Duplicates++
			continue
		}
		seenPrefixes[value] = struct{}{}
		result.Prefixes = append(result.Prefixes, prefix)
	}
	sort.Strings(result.Domains)
	sort.Slice(result.Prefixes, func(i, j int) bool {
		return result.Prefixes[i].String() < result.Prefixes[j].String()
	})
	result.Stats.UniqueEntries = len(result.Domains) + len(result.Prefixes)
	return result, nil
}

func readLines(reader io.Reader) ([]lineEntry, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	var entries []lineEntry
	for line := 1; scanner.Scan(); line++ {
		value := strings.TrimSpace(scanner.Text())
		if value == "" || strings.HasPrefix(value, "#") {
			continue
		}
		if strings.ContainsAny(value, " \t") {
			return nil, fmt.Errorf("line %d: whitespace inside entry %q", line, value)
		}
		entries = append(entries, lineEntry{Number: line, Value: value})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read source list: %w", err)
	}
	return entries, nil
}
