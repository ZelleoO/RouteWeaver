package sources

import (
	"bufio"
	"fmt"
	"io"
	"net/netip"
	"sort"
	"strings"
	"unicode"

	"github.com/ZelleoO/RouteWeaver/internal/routing"
)

type ParsedList struct {
	Domains  []string
	Prefixes []netip.Prefix
	Stats    ParseStats
}

type ParseStats struct {
	InputEntries    int
	UniqueEntries   int
	Duplicates      int
	RejectedEntries int
}

type ParseOptions struct {
	// InvalidEntries is "reject" (default) or "skip".
	InvalidEntries string
	// Both limits are required when InvalidEntries is "skip".
	MaxInvalidEntries int
	MaxInvalidPercent float64
}

type lineEntry struct {
	Number int
	Value  string
}

// ParseDomainList parses a strict one-domain-per-line list.
func ParseDomainList(reader io.Reader) (ParsedList, error) {
	return ParseDomainListWithOptions(reader, ParseOptions{})
}

// ParseDomainListWithOptions supports explicitly bounded skipping of malformed
// records. The default and zero-value policy is strict rejection.

func isWhitespace(character rune) bool {
	return unicode.IsSpace(character) || (character >= '\u001c' && character <= '\u001f')
}

func ParseDomainListWithOptions(reader io.Reader, options ParseOptions) (ParsedList, error) {
	policy := options.InvalidEntries
	if policy == "" {
		policy = "reject"
	}
	if policy != "reject" && policy != "skip" {
		return ParsedList{}, fmt.Errorf("invalid_entries must be reject or skip")
	}
	if policy == "skip" {
		if options.MaxInvalidEntries < 1 || options.MaxInvalidPercent <= 0 || options.MaxInvalidPercent > 1 {
			return ParsedList{}, fmt.Errorf("skip policy requires max_invalid_entries > 0 and max_invalid_percent in (0, 1]")
		}
	} else if options.MaxInvalidEntries != 0 || options.MaxInvalidPercent != 0 {
		return ParsedList{}, fmt.Errorf("invalid-entry limits require invalid_entries: skip")
	}

	entries, err := readLines(reader, true)
	if err != nil {
		return ParsedList{}, err
	}
	result := ParsedList{}
	seen := make(map[string]struct{}, len(entries))
	for _, item := range entries {
		result.Stats.InputEntries++
		if strings.IndexFunc(item.Value, isWhitespace) >= 0 {
			if policy == "reject" {
				return ParsedList{}, fmt.Errorf("line %d: whitespace inside entry %q", item.Number, item.Value)
			}
			result.Stats.RejectedEntries++
			continue
		}
		domain, err := routing.NormalizeDomain(item.Value)
		if err != nil {
			if policy == "reject" {
				return ParsedList{}, fmt.Errorf("line %d: %w", item.Number, err)
			}
			result.Stats.RejectedEntries++
			continue
		}
		if _, exists := seen[domain]; exists {
			result.Stats.Duplicates++
			continue
		}
		seen[domain] = struct{}{}
		result.Domains = append(result.Domains, domain)
	}
	if result.Stats.InputEntries == 0 {
		return ParsedList{}, fmt.Errorf("domain list contains no entries")
	}
	if result.Stats.RejectedEntries > options.MaxInvalidEntries && policy == "skip" {
		return ParsedList{}, fmt.Errorf("rejected entry count %d exceeds max_invalid_entries %d",
			result.Stats.RejectedEntries, options.MaxInvalidEntries)
	}
	if policy == "skip" {
		rejectedPercent := float64(result.Stats.RejectedEntries) / float64(result.Stats.InputEntries) * 100
		if rejectedPercent > options.MaxInvalidPercent {
			return ParsedList{}, fmt.Errorf("rejected entry rate %.4f%% exceeds max_invalid_percent %.4f%%",
				rejectedPercent, options.MaxInvalidPercent)
		}
	}
	if len(result.Domains) == 0 {
		return ParsedList{}, fmt.Errorf("domain list contains no valid domains")
	}
	sort.Strings(result.Domains)
	result.Stats.UniqueEntries = len(result.Domains)
	return result, nil
}

// ParseIPList parses one IP address or CIDR per line.
func ParseIPList(reader io.Reader) (ParsedList, error) {
	entries, err := readLines(reader, false)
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
	entries, err := readLines(reader, false)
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

func readLines(reader io.Reader, allowWhitespace bool) ([]lineEntry, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	var entries []lineEntry
	for line := 1; scanner.Scan(); line++ {
		value := strings.TrimSpace(scanner.Text())
		if value == "" || strings.HasPrefix(value, "#") {
			continue
		}
		if !allowWhitespace && strings.IndexFunc(value, isWhitespace) >= 0 {
			return nil, fmt.Errorf("line %d: whitespace inside entry %q", line, value)
		}
		entries = append(entries, lineEntry{Number: line, Value: value})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read source list: %w", err)
	}
	return entries, nil
}
