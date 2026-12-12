package threexui

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Diagnostic is a safe, value-free compatibility finding. It never includes
// raw Xray settings, client identifiers, addresses, or credentials.
type Diagnostic struct {
	Code    string
	Level   string
	Message string
}

// DiagnoseTemplate reports all currently detectable 3x-ui compatibility
// blockers without changing the panel template. The normal API client still
// rejects malformed top-level/outbound structures before this function runs.
func DiagnoseTemplate(template Template) ([]Diagnostic, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(template.RawConfig, &root); err != nil || root == nil {
		return nil, fmt.Errorf("current panel template is not a JSON object")
	}
	var findings []Diagnostic
	add := func(code, message string) {
		findings = append(findings, Diagnostic{Code: code, Level: "BLOCKER", Message: message})
	}
	warn := func(code, message string) {
		findings = append(findings, Diagnostic{Code: code, Level: "WARNING", Message: message})
	}

	var outbounds []struct {
		Tag      string          `json:"tag"`
		Protocol string          `json:"protocol"`
		Settings json.RawMessage `json:"settings"`
	}
	if err := json.Unmarshal(root["outbounds"], &outbounds); err != nil || outbounds == nil {
		add("OUTBOUNDS_INVALID", "outbounds must be a valid array")
	} else {
		seen := map[string]bool{}
		for i, outbound := range outbounds {
			tag := strings.TrimSpace(outbound.Tag)
			if tag == "" {
				add("OUTBOUND_TAG_MISSING", fmt.Sprintf("outbound at index %d has no tag", i))
			} else if seen[tag] {
				add("OUTBOUND_TAG_DUPLICATE", fmt.Sprintf("outbound tag %q is duplicated", tag))
			}
			seen[tag] = true
			if hasPrivateFinalBlock(outbound.Settings) {
				warn("PRIVATE_FINAL_BLOCK_PRESENT", fmt.Sprintf("outbound %q blocks geoip:private in settings.finalRules; compatible only when the generated private_action is BLOCK and the selected private outbound is a blackhole outbound", tag))
			}
			if strings.EqualFold(outbound.Protocol, "dns") && hasNumericZeroDNSQType(outbound.Settings) {
				add("DNS_QTYPE_ZERO_REWRITE", fmt.Sprintf("DNS outbound %q uses numeric qType 0, which the pinned 3x-ui save path rewrites", tag))
			}
		}
	}

	var routing map[string]json.RawMessage
	if raw := root["routing"]; len(raw) == 0 || string(raw) == "null" {
		add("ROUTING_MISSING", "routing object is missing")
	} else if err := json.Unmarshal(raw, &routing); err != nil || routing == nil {
		add("ROUTING_INVALID", "routing must be a JSON object")
	} else {
		var rules []json.RawMessage
		rawRules := routing["rules"]
		if len(rawRules) == 0 || string(rawRules) == "null" {
			add("API_RULE_MISSING", "3x-ui internal API routing rule is missing; the panel may auto-insert it during save, preventing exact rollback")
		} else if err := json.Unmarshal(rawRules, &rules); err != nil {
			add("ROUTING_RULES_INVALID", "routing.rules must be a valid array")
		} else {
			apiCount := 0
			for i, rule := range rules {
				if isPanelAPIRule(rule) {
					apiCount++
					if i != 0 {
						add("API_RULE_NOT_FIRST", "3x-ui internal API routing rule is not first")
					}
					continue
				}
				add("UNMANAGED_ROUTING_RULE", fmt.Sprintf("routing rule at index %d is not the recognized 3x-ui API rule; automatic merge is not supported", i))
			}
			if apiCount == 0 {
				add("API_RULE_MISSING", "3x-ui internal API routing rule is missing; the panel may auto-insert it during save, preventing exact rollback")
			} else if apiCount > 1 {
				add("API_RULE_DUPLICATE", "multiple 3x-ui internal API routing rules are present")
			}
		}
	}

	return findings, nil
}

