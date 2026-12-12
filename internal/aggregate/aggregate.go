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
	LocalUseAllowed bool
	LocalUseEvidence *LicenseEvidenceInfo
	LicenseEvidence *LicenseEvidenceInfo
	Attribution string
	AttributionRequired bool
	RedistributionAllowed bool
	CommercialUseAllowed *bool
	ShareAlike *bool
	Manual bool
	Parsed sources.ParsedList
}

type LicenseEvidenceInfo struct {
	Type string `json:"type"`
	URL string `json:"url"`
	Scope string `json:"scope"`
	ReviewedAt string `json:"reviewed_at"`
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
	LocalUseAllowed bool `json:"local_use_allowed,omitempty"`
	LocalUseEvidence *LicenseEvidenceInfo `json:"local_use_evidence,omitempty"`
	LicenseEvidence *LicenseEvidenceInfo `json:"license_evidence,omitempty"`
	Attribution string `json:"attribution,omitempty"`
	AttributionRequired bool `json:"attribution_required"`
	RedistributionAllowed bool `json:"redistribution_allowed"`
	CommercialUseAllowed *bool `json:"commercial_use_allowed,omitempty"`
	ShareAlike *bool `json:"share_alike,omitempty"`
	Manual bool `json:"manual,omitempty"`
	DomainCount int `json:"domain_count"`
	PrefixCount int `json:"prefix_count"`
}

type Conflict struct {
	Kind string `json:"kind"`
	Entry string `json:"entry"`
	OtherEntry string `json:"other_entry,omitempty"`
	Categories []string `json:"categories"`
	Sources []string `json:"sources"`
	Reason string `json:"reason"`
	Resolved bool `json:"resolved"`
	WinnerCategory string `json:"winner_category,omitempty"`
}

type Result struct {
	GeoSiteAlias string `json:"geosite_alias,omitempty"`
	GeoIPAlias string `json:"geoip_alias,omitempty"`
	Sources []SourceInfo `json:"sources"`
	Domains map[string][]string `json:"domains"`
	Prefixes map[string][]string `json:"prefixes"`
	Conflicts []Conflict `json:"conflicts"`
	CanPublish bool `json:"can_publish"`
	CanRedistribute bool `json:"can_redistribute"`
}

type domainOwner struct {
	category string
	source string
	value string
	manual bool
}

type prefixOwner struct {
	category string
	source string
	prefix netip.Prefix
	manual bool
}

// Build aggregates validated source data. Conflicts between external sources
// require review; explicit local overrides are resolved by the declared policy order.
func Build(inputs []SourceData) (Result, error) {
	result := Result{
		Sources: make([]SourceInfo, 0, len(inputs)),
		Domains: make(map[string][]string),
		Prefixes: make(map[string][]string),
		CanPublish: true,
		CanRedistribute: true,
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
			LicenseName: input.LicenseName, LicenseURL: input.LicenseURL, LocalUseAllowed: input.LocalUseAllowed || input.RedistributionAllowed, LocalUseEvidence: input.LocalUseEvidence, LicenseEvidence: input.LicenseEvidence, Attribution: input.Attribution,
			AttributionRequired: input.AttributionRequired, RedistributionAllowed: input.RedistributionAllowed,
			CommercialUseAllowed: input.CommercialUseAllowed, ShareAlike: input.ShareAlike,
			Manual: input.Manual, DomainCount: len(input.Parsed.Domains), PrefixCount: len(input.Parsed.Prefixes),
		}
		result.Sources = append(result.Sources, info)
		if !input.Manual && (!input.RedistributionAllowed || input.CommercialUseAllowed == nil || !*input.CommercialUseAllowed || input.ShareAlike == nil || *input.ShareAlike || input.LicenseEvidence == nil || input.LicenseEvidence.Scope != "feed-data") {
			result.CanRedistribute = false
		}
		for _, domain := range input.Parsed.Domains {
			if strings.TrimSpace(domain) == "" {
				return Result{}, fmt.Errorf("source %q contains an empty normalized domain", input.SourceID)
			}
			result.Domains[input.Category] = append(result.Domains[input.Category], domain)
			domainOwners[domain] = append(domainOwners[domain], domainOwner{
				category: input.Category, source: input.SourceID, value: domain, manual: input.Manual,
			})
		}
		for _, prefix := range input.Parsed.Prefixes {
			if !prefix.IsValid() {
				return Result{}, fmt.Errorf("source %q contains an invalid normalized prefix", input.SourceID)
			}
			prefix = prefix.Masked()
			result.Prefixes[input.Category] = append(result.Prefixes[input.Category], prefix.String())
			prefixOwners = append(prefixOwners, prefixOwner{
				category: input.Category, source: input.SourceID, prefix: prefix, manual: input.Manual,
			})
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
	result.CanPublish = true
	for _, conflict := range result.Conflicts {
		if !conflict.Resolved {
			result.CanPublish = false
			break
		}
	}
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
				if conflict, ok := resolveDomainPair(current[i], current[j]); ok {
					conflicts = append(conflicts, conflict)
				}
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
					if conflict, ok := resolveDomainPair(prior, now); ok {
						conflicts = append(conflicts, conflict)
					}
				}
			}
		}
		seen[domain] = append(seen[domain], current...)
	}
	return conflicts
}

func resolveDomainPair(a, b domainOwner) (Conflict, bool) {
	if a.category == b.category {
		return Conflict{}, false
	}
	resolved := a.manual || b.manual
	reason := "different external source categories overlap; manual review is required"
	winner := ""
	if resolved {
		winner = higherPriorityCategory(a.category, b.category)
		reason = "local override participates; configured routing precedence determines the winning category"
	}
	conflict := makeConflict("domain-overlap", a.value, b.value,
		[]string{a.category, b.category}, []string{a.source, b.source}, reason)
	conflict.Resolved = resolved
	conflict.WinnerCategory = winner
	return conflict, true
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
				resolved := prior.manual || current.manual
				reason := "different external source categories overlap; manual review is required"
				winner := ""
				if resolved {
					winner = higherPriorityCategory(prior.category, current.category)
					reason = "local override participates; configured routing precedence determines the winning category"
				}
				conflict := makeConflict("ip-overlap", prior.prefix.String(), current.prefix.String(),
					[]string{prior.category, current.category}, []string{prior.source, current.source}, reason)
				conflict.Resolved = resolved
				conflict.WinnerCategory = winner
				conflicts = append(conflicts, conflict)
			}
		}
		seen[current.prefix] = append(seen[current.prefix], current)
	}
	return conflicts
}

func higherPriorityCategory(a, b string) string {
	priority := map[string]int{
		"blocked": 0, "private": 1, "force-vpn": 2, "force-direct": 3,
		"blocked-domains": 4, "blocked-ipv4": 4, "blocked-ipv6": 4,
	}
	if priority[a] <= priority[b] {
		return a
	}
	return b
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
