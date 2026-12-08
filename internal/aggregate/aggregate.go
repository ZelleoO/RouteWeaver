package aggregate

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"github.com/ZelleoO/RouteWeaver/internal/sources"
)

type SourceData struct {
	SourceID string
	Category string
	Format string
	URL string
	UpdatedAt string
	RawSHA256 string
	LicenseName string
	LicenseURL string
	Attribution string
	AttributionRequired bool
	RedistributionAllowed bool
	Parsed sources.ParsedList
}

type SourceInfo struct {
	SourceID string `json:"source_id"`
	Category string `json:"category"`
	Format string `json:"format,omitempty"`
	URL string `json:"url,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	RawSHA256 string `json:"raw_sha256,omitempty"`
	LicenseName string `json:"license_name,omitempty"`
	LicenseURL string `json:"license_url,omitempty"`
	Attribution string `json:"attribution,omitempty"`
	AttributionRequired bool `json:"attribution_required"`
	RedistributionAllowed bool `json:"redistribution_allowed"`
	DomainCount int `json:"domain_count"`
	PrefixCount int `json:"prefix_count"`
}

type Conflict struct {
	Kind       string   `json:"kind"`
	Entry      string   `json:"entry"`
	OtherEntry string   `json:"other_entry,omitempty"`
	Categories []string `json:"categories"`
	Sources    []string `json:"sources"`
	Reason     string   `json:"reason"`
}

type Result struct {
	Sources    []SourceInfo        `json:"sources"`
	Domains    map[string][]string `json:"domains"`
	Prefixes   map[string][]string `json:"prefixes"`
	Conflicts  []Conflict          `json:"conflicts"`
	CanPublish bool                `json:"can_publish"`
}

type domainOwner struct {
	category string
	source   string
	value    string
}

type prefixOwner struct {
	category string
	source   string
	prefix   netip.Prefix
}

// Build aggregates validated source data. Cross-category overlaps are reported
// as unresolved conflicts and block publication until an operator reviews them.
func Build(inputs []SourceData) (Result, error) {
	result := Result{
		Sources: make([]SourceInfo, 0, len(inputs)),
		Domains: make(map[string][]string),
		Prefixes: make(map[string][]string),
		CanPublish: true,
	}
	domainOwners := make(map[string][]domainOwner)
	var prefixOwners []prefixOwner

	for _, input := range inputs {
		if strings.TrimSpace(input.SourceID) == "" {
			return Result{}, fmt.Errorf("source id is required")
		}
		if !validCategory(input.Category) {
			return Result{}, fmt.Errorf("source %q has unsupported category %q", input.SourceID, input.Category)
		}
		info := SourceInfo{
			SourceID: input.SourceID, Category: input.Category, Format: input.Format,
			URL: input.URL, UpdatedAt: input.UpdatedAt, RawSHA256: input.RawSHA256,
			LicenseName: input.LicenseName, LicenseURL: input.LicenseURL, Attribution: input.Attribution,
			AttributionRequired: input.AttributionRequired, RedistributionAllowed: input.RedistributionAllowed,
			DomainCount: len(input.Parsed.Domains), PrefixCount: len(input.Parsed.Prefixes),
		}
		result.Sources = append(result.Sources, info)
		for _, domain := range input.Parsed.Domains {
			if strings.TrimSpace(domain) == "" {
				return Result{}, fmt.Errorf("source %q contains an empty normalized domain", input.SourceID)
			}
			result.Domains[input.Category] = append(result.Domains[input.Category], domain)
			domainOwners[domain] = append(domainOwners[domain], domainOwner{category: input.Category, source: input.SourceID, value: domain})
		}
		for _, prefix := range input.Parsed.Prefixes {
			if !prefix.IsValid() {
				return Result{}, fmt.Errorf("source %q contains an invalid normalized prefix", input.SourceID)
			}
			prefix = prefix.Masked()
			result.Prefixes[input.Category] = append(result.Prefixes[input.Category], prefix.String())
			prefixOwners = append(prefixOwners, prefixOwner{category: input.Category, source: input.SourceID, prefix: prefix})
		}
	}

	sort.Slice(result.Sources, func(i, j int) bool {
		return result.Sources[i].SourceID < result.Sources[j].SourceID
	})
	for category, values := range result.Domains {
		result.Domains[category] = uniqueSorted(values)
	}
	for category, values := range result.Prefixes {
		result.Prefixes[category] = uniqueSorted(values)
	}

	result.Conflicts = append(result.Conflicts, findDomainConflicts(domainOwners)...)
	result.Conflicts = append(result.Conflicts, findPrefixConflicts(prefixOwners)...)
	sort.Slice(result.Conflicts, func(i, j int) bool {
		if result.Conflicts[i].Kind != result.Conflicts[j].Kind {
			return result.Conflicts[i].Kind < result.Conflicts[j].Kind
		}
		if result.Conflicts[i].Entry != result.Conflicts[j].Entry {
			return result.Conflicts[i].Entry < result.Conflicts[j].Entry
		}
		return result.Conflicts[i].OtherEntry < result.Conflicts[j].OtherEntry
	})
	result.CanPublish = len(result.Conflicts) == 0
	return result, nil
}

func findDomainConflicts(owners map[string][]domainOwner) []Conflict {
	domains := make([]string, 0, len(owners))
	for domain := range owners {
		domains = append(domains, domain)
	}
	sort.Slice(domains, func(i, j int) bool {
		di, dj := strings.Count(domains[i], "."), strings.Count(domains[j], ".")
		if di != dj {
			return di < dj
		}
		return domains[i] < domains[j]
	})
	seen := make(map[string][]domainOwner)
	var conflicts []Conflict
	for _, domain := range domains {
		current := owners[domain]
		for i := 0; i < len(current); i++ {
			for j := i + 1; j < len(current); j++ {
				if current[i].category == current[j].category {
					continue
				}
				conflicts = append(conflicts, makeConflict("domain-overlap", current[i].value, current[j].value,
					[]string{current[i].category, current[j].category}, []string{current[i].source, current[j].source},
					"domain rules overlap across different routing categories"))
			}
		}
		remaining := domain
		for {
			index := strings.IndexByte(remaining, '.')
			if index < 0 {
				break
			}
			remaining = remaining[index+1:]
			for _, prior := range seen[remaining] {
				for _, now := range current {
					if prior.category == now.category {
						continue
					}
					conflicts = append(conflicts, makeConflict("domain-overlap", prior.value, now.value,
						[]string{prior.category, now.category}, []string{prior.source, now.source},
						"domain rules overlap across different routing categories"))
				}
			}
		}
		seen[domain] = append(seen[domain], current...)
	}
	return conflicts
}

func findPrefixConflicts(owners []prefixOwner) []Conflict {
	sort.Slice(owners, func(i, j int) bool {
		a, b := owners[i].prefix, owners[j].prefix
		if a.Addr().Is4() != b.Addr().Is4() {
			return a.Addr().Is4()
		}
		if comparison := a.Addr().Compare(b.Addr()); comparison != 0 {
			return comparison < 0
		}
		return a.Bits() < b.Bits()
	})
	seen := make(map[netip.Prefix][]prefixOwner)
	var conflicts []Conflict
	for _, current := range owners {
		address := current.prefix.Addr()
		for bits := 0; bits <= current.prefix.Bits(); bits++ {
			ancestor := netip.PrefixFrom(address, bits).Masked()
			for _, prior := range seen[ancestor] {
				if prior.category == current.category {
					continue
				}
				conflicts = append(conflicts, makeConflict("ip-overlap", prior.prefix.String(), current.prefix.String(),
					[]string{prior.category, current.category}, []string{prior.source, current.source},
					"IP prefixes overlap across different routing categories"))
			}
		}
		seen[current.prefix] = append(seen[current.prefix], current)
	}
	return conflicts
}

func makeConflict(kind, entry, other string, categories, sources []string, reason string) Conflict {
	return Conflict{
		Kind: kind, Entry: entry, OtherEntry: other,
		Categories: uniqueSorted(categories), Sources: uniqueSorted(sources), Reason: reason,
	}
}

func uniqueSorted(values []string) []string {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	result := make([]string, 0, len(set))
	for value := range set {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func validCategory(category string) bool {
	switch category {
	case "blocked-domains", "blocked-ipv4", "blocked-ipv6", "force-vpn", "force-direct", "blocked":
		return true
	default:
		return false
	}
}
