package threexui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type routingFragment struct {
	Routing struct {
		DomainStrategy string            `json:"domainStrategy"`
		Rules          []json.RawMessage `json:"rules"`
	} `json:"routing"`
	DNS json.RawMessage `json:"dns"`
}

type Preview struct {
	Config         []byte
	AddedRules     int
	PreservedRules int
	OutboundTags   []string
}

// BuildRoutingPreview preserves the 3x-ui internal API rule and every existing
// operator routing rule in its original order, then appends RouteWeaver rules.
// Existing operator rules retain first-match precedence over generated rules.
func BuildRoutingPreview(template Template, generatedRouting []byte) (Preview, error) {
	if len(template.RawConfig) == 0 { return Preview{}, errors.New("3x-ui template is empty") }
	var current map[string]json.RawMessage
	if err := json.Unmarshal(template.RawConfig, &current); err != nil || current == nil { return Preview{}, errors.New("3x-ui template is not a valid JSON object") }

	var currentOutbounds []struct {
		Tag string `json:"tag"`
		Protocol string `json:"protocol"`
		Settings json.RawMessage `json:"settings"`
	}
	if raw, ok := current["outbounds"]; !ok || json.Unmarshal(raw, &currentOutbounds) != nil || currentOutbounds == nil {
		return Preview{}, errors.New("3x-ui template has no valid outbounds array")
	}
	available := make(map[string]struct{}, len(currentOutbounds))
	tags := make([]string, 0, len(currentOutbounds))
	for _, outbound := range currentOutbounds {
		if strings.TrimSpace(outbound.Tag) == "" { return Preview{}, errors.New("3x-ui template contains an outbound without a tag") }
		if _, exists := available[outbound.Tag]; exists { return Preview{}, fmt.Errorf("3x-ui template contains duplicate outbound tag %q", outbound.Tag) }
		available[outbound.Tag] = struct{}{}
		tags = append(tags, outbound.Tag)

		if strings.EqualFold(outbound.Protocol, "dns") && hasNumericZeroDNSQType(outbound.Settings) {
			return Preview{}, fmt.Errorf("DNS outbound %q contains numeric qType 0, which 3x-ui rewrites on save; refusing preview", outbound.Tag)
		}
	}

	var fragment routingFragment
	if err := json.Unmarshal(generatedRouting, &fragment); err != nil { return Preview{}, errors.New("generated RouteWeaver routing fragment is invalid JSON") }
	if len(fragment.Routing.Rules) == 0 { return Preview{}, errors.New("generated RouteWeaver routing fragment contains no rules") }
	privateOutbound, hasPrivatePolicy := privateRuleOutbound(fragment.Routing.Rules)
	privateBlockProfile := false
	if hasPrivatePolicy {
		protocol := outboundProtocol(currentOutbounds, privateOutbound)
		if protocol != "freedom" && protocol != "blackhole" {
			return Preview{}, fmt.Errorf("generated private policy references unsupported outbound protocol %q", protocol)
		}
		privateBlockProfile = protocol == "blackhole"
	}
	if hasPrivateFinalBlockInOutbounds(currentOutbounds) && (!hasPrivatePolicy || !privateBlockProfile) {
		return Preview{}, fmt.Errorf("existing outbound finalRules block geoip:private; generated private action uses non-BLOCK outbound %q", privateOutbound)
	}
	if len(fragment.DNS) > 0 && string(fragment.DNS) != "null" {
		return Preview{}, errors.New("3x-ui preview does not support generated DNS policy yet; refusing to silently omit the DNS config. Use standard Xray prepare or configure DNS manually.")
	}
	for i, rawRule := range fragment.Routing.Rules {
		var rule struct { OutboundTag string `json:"outboundTag"` }
		if err := json.Unmarshal(rawRule, &rule); err != nil || strings.TrimSpace(rule.OutboundTag) == "" { return Preview{}, fmt.Errorf("generated routing rule %d has no valid outboundTag", i) }
		if _, exists := available[rule.OutboundTag]; !exists { return Preview{}, fmt.Errorf("generated routing rule %d references missing outbound tag %q", i, rule.OutboundTag) }
	}

	routing := make(map[string]json.RawMessage)
	if raw, exists := current["routing"]; exists && string(raw) != "null" {
		if err := json.Unmarshal(raw, &routing); err != nil || routing == nil { return Preview{}, errors.New("existing Xray routing settings are invalid") }
	}
	var existing []json.RawMessage
	if raw, exists := routing["rules"]; exists {
		if err := json.Unmarshal(raw, &existing); err != nil { return Preview{}, errors.New("existing Xray routing.rules is invalid") }
	}
	if len(existing) == 0 || !isPanelAPIRule(existing[0]) {
		return Preview{}, errors.New("3x-ui internal API routing rule must be the first existing rule; refusing a non-reversible or ambiguous merge")
	}
	for i, rule := range existing[1:] {
		if isPanelAPIRule(rule) {
			return Preview{}, fmt.Errorf("duplicate 3x-ui internal API routing rule at existing index %d", i+1)
		}
	}
	if privateBlockProfile && !hasLeadingPrivateIPBlockRule(existing, currentOutbounds) {
		return Preview{}, errors.New("server-side private BLOCK profile requires the existing geoip:private BLOCK rule immediately after the 3x-ui API rule; refusing to place it behind unmanaged rules")
	}
	// Xray evaluates routing rules in order. Keep every operator-owned rule
	// byte-for-byte (semantically) in its original position after the panel API
	// rule, then append RouteWeaver rules. Existing operator rules therefore
	// retain precedence over generated policy; they are never silently moved
	// behind a broader RouteWeaver match or discarded.
	mergedRules := make([]json.RawMessage, 0, len(existing)+len(fragment.Routing.Rules))
	mergedRules = append(mergedRules, existing...)
	mergedRules = append(mergedRules, fragment.Routing.Rules...)
	rulesJSON, err := json.Marshal(mergedRules)
	if err != nil { return Preview{}, fmt.Errorf("encode generated routing rules: %w", err) }
	routing["rules"] = rulesJSON
	if fragment.Routing.DomainStrategy != "" {
		strategyJSON, err := json.Marshal(fragment.Routing.DomainStrategy)
		if err != nil { return Preview{}, fmt.Errorf("encode generated domain strategy: %w", err) }
		routing["domainStrategy"] = strategyJSON
	}
	routingJSON, err := json.Marshal(routing)
	if err != nil { return Preview{}, fmt.Errorf("encode merged Xray routing settings: %w", err) }
	current["routing"] = routingJSON
	output, err := json.MarshalIndent(current, "", "  ")
	if err != nil { return Preview{}, fmt.Errorf("encode Xray preview: %w", err) }
	output = append(output, '\n')
	if !json.Valid(output) || bytes.TrimSpace(output)[0] != '{' { return Preview{}, errors.New("generated Xray preview failed JSON validation") }
	return Preview{Config: output, AddedRules: len(fragment.Routing.Rules), PreservedRules: len(existing)-1, OutboundTags: tags}, nil
}

// ValidatePreviewForCurrent allows only RouteWeaver routing changes on top of
// the exact live template. It requires the complete existing operator rule
// sequence to remain an unchanged prefix and rejects stale or unsafe previews.
func ValidatePreviewForCurrent(current Template, desiredRaw []byte) error {
	var before, desired map[string]json.RawMessage
	if err := json.Unmarshal(current.RawConfig, &before); err != nil || before == nil { return errors.New("current panel template is invalid") }
	if err := json.Unmarshal(desiredRaw, &desired); err != nil || desired == nil { return errors.New("preview must be a JSON object") }
	for key, raw := range before {
		if key == "routing" { continue }
		other, ok := desired[key]
		if !ok || !sameJSON(raw, other) { return fmt.Errorf("preview is stale or modifies unmanaged top-level setting %q", key) }
	}
	for key := range desired {
		if key == "routing" { continue }
		if _, ok := before[key]; !ok { return fmt.Errorf("preview adds unmanaged top-level setting %q", key) }
	}
	var beforeRouting, desiredRouting map[string]json.RawMessage
	if raw := before["routing"]; len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &beforeRouting); err != nil || beforeRouting == nil { return errors.New("current panel routing settings are invalid") }
	}
	if raw := desired["routing"]; len(raw) == 0 || json.Unmarshal(raw, &desiredRouting) != nil || desiredRouting == nil { return errors.New("preview has no valid routing object") }
	var oldRules, newRules []json.RawMessage
	if raw := beforeRouting["rules"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &oldRules); err != nil { return errors.New("current panel routing rules are invalid") }
	}
	if len(oldRules) == 0 || !isPanelAPIRule(oldRules[0]) {
		return errors.New("current template must contain the 3x-ui internal API rule as its first rule")
	}
	for i, rule := range oldRules[1:] {
		if isPanelAPIRule(rule) {
			return fmt.Errorf("current template contains a duplicate 3x-ui internal API rule at index %d", i+1)
		}
	}
	if raw := desiredRouting["rules"]; len(raw) == 0 || json.Unmarshal(raw, &newRules) != nil || len(newRules) <= len(oldRules) {
		return errors.New("preview must preserve all existing routing rules and append non-empty RouteWeaver rules")
	}
	for i, oldRule := range oldRules {
		if !sameJSON(oldRule, newRules[i]) {
			return fmt.Errorf("preview changes or reorders existing operator routing rule at index %d", i)
		}
	}
	for key, raw := range beforeRouting {
		if key == "rules" || key == "domainStrategy" { continue }
		other, ok := desiredRouting[key]
		if !ok || !sameJSON(raw, other) { return fmt.Errorf("preview modifies unmanaged routing setting %q", key) }
	}
	for key := range desiredRouting {
		if key == "rules" || key == "domainStrategy" { continue }
		if _, ok := beforeRouting[key]; !ok { return fmt.Errorf("preview adds unmanaged routing setting %q", key) }
	}
	var outbounds []struct { Tag string `json:"tag"`; Protocol string `json:"protocol"`; Settings json.RawMessage `json:"settings"` }
	if err := json.Unmarshal(before["outbounds"], &outbounds); err != nil || outbounds == nil { return errors.New("current panel outbounds are invalid") }
	available := make(map[string]bool, len(outbounds))
	for _, outbound := range outbounds {
		if outbound.Tag == "" || available[outbound.Tag] { return errors.New("current panel contains invalid or duplicate outbound tags") }
		available[outbound.Tag] = true

		if strings.EqualFold(outbound.Protocol, "dns") && hasNumericZeroDNSQType(outbound.Settings) {
			return fmt.Errorf("DNS outbound %q contains numeric qType 0, which 3x-ui rewrites on save; refusing apply", outbound.Tag)
		}
	}
	privateOutbound, hasPrivatePolicy := privateRuleOutbound(newRules[len(oldRules):])
	privateBlockProfile := false
	if hasPrivatePolicy {
		protocol := outboundProtocol(outbounds, privateOutbound)
		if protocol != "freedom" && protocol != "blackhole" {
			return fmt.Errorf("preview private policy references unsupported outbound protocol %q", protocol)
		}
		privateBlockProfile = protocol == "blackhole"
	}
	if hasPrivateFinalBlockInOutbounds(outbounds) && (!hasPrivatePolicy || !privateBlockProfile) {
		return errors.New("existing outbound finalRules block geoip:private; preview must route private destinations through a verified BLOCK outbound")
	}
	if privateBlockProfile && !hasLeadingPrivateIPBlockRule(oldRules, outbounds) {
		return errors.New("server-side private BLOCK profile requires the existing geoip:private BLOCK rule immediately after the 3x-ui API rule")
	}
	for i, raw := range newRules[len(oldRules):] {
		var rule struct { OutboundTag string `json:"outboundTag"` }
		if err := json.Unmarshal(raw, &rule); err != nil || rule.OutboundTag == "" || !available[rule.OutboundTag] {
			return fmt.Errorf("preview rule %d references an invalid or unavailable outbound tag", i)
		}
	}
	return nil
}

func hasLeadingPrivateIPBlockRule(existing []json.RawMessage, outbounds []struct {
	Tag string `json:"tag"`
	Protocol string `json:"protocol"`
	Settings json.RawMessage `json:"settings"`
}) bool {
	if len(existing) < 2 { return false }
	var rule struct {
		OutboundTag string `json:"outboundTag"`
		IP []string `json:"ip"`
	}
	if json.Unmarshal(existing[1], &rule) != nil { return false }
	matchesPrivate := false
	for _, selector := range rule.IP {
		if strings.EqualFold(selector, "geoip:private") { matchesPrivate = true; break }
	}
	return matchesPrivate && outboundUsesBlackhole(outbounds, rule.OutboundTag)
}

func hasPrivateFinalBlockInOutbounds(outbounds []struct {
	Tag string `json:"tag"`
	Protocol string `json:"protocol"`
	Settings json.RawMessage `json:"settings"`
}) bool {
	for _, outbound := range outbounds {
		if hasPrivateFinalBlock(outbound.Settings) { return true }
	}
	return false
}

func privateRuleOutbound(rules []json.RawMessage) (string, bool) {
	privateOutbound := ""
	foundDomain, foundIP := false, false
	for _, raw := range rules {
		var rule struct {
			RuleTag string `json:"ruleTag"`
			OutboundTag string `json:"outboundTag"`
		}
		if json.Unmarshal(raw, &rule) != nil { continue }
		switch rule.RuleTag {
		case "rw-private-domains":
			foundDomain = true
		case "rw-private-ip":
			foundIP = true
		default:
			continue
		}
		if strings.TrimSpace(rule.OutboundTag) == "" { return "", false }
		if privateOutbound != "" && privateOutbound != rule.OutboundTag { return "", false }
		privateOutbound = rule.OutboundTag
	}
	return privateOutbound, foundDomain && foundIP
}

func outboundProtocol(outbounds []struct {
	Tag string `json:"tag"`
	Protocol string `json:"protocol"`
	Settings json.RawMessage `json:"settings"`
}, tag string) string {
	for _, outbound := range outbounds {
		if outbound.Tag == tag { return strings.ToLower(strings.TrimSpace(outbound.Protocol)) }
	}
	return ""
}

func outboundUsesBlackhole(outbounds []struct {
	Tag string `json:"tag"`
	Protocol string `json:"protocol"`
	Settings json.RawMessage `json:"settings"`
}, tag string) bool {
	for _, outbound := range outbounds {
		if outbound.Tag == tag { return strings.EqualFold(outbound.Protocol, "blackhole") }
	}
	return false
}

func isPanelAPIRule(raw json.RawMessage) bool {
	var rule map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rule); err != nil || rule == nil { return false }
	var ruleType, outbound string
	if json.Unmarshal(rule["type"], &ruleType) != nil || ruleType != "field" { return false }
	if json.Unmarshal(rule["outboundTag"], &outbound) != nil || outbound != "api" { return false }
	var inbound string
	if json.Unmarshal(rule["inboundTag"], &inbound) == nil {
		if inbound != "api" { return false }
	} else {
		var tags []string
		if json.Unmarshal(rule["inboundTag"], &tags) != nil || len(tags) != 1 || tags[0] != "api" { return false }
	}
	for key, value := range rule {
		switch key {
		case "type", "outboundTag", "inboundTag":
		case "enabled":
			var enabled bool
			if json.Unmarshal(value, &enabled) != nil || !enabled { return false }
		default:
			return false
		}
	}
	return true
}

func hasPrivateFinalBlock(raw json.RawMessage) bool {
	var settings struct { FinalRules []struct { Action string `json:"action"`; IP []string `json:"ip"` } `json:"finalRules"` }
	if len(raw) == 0 || json.Unmarshal(raw, &settings) != nil { return false }
	for _, rule := range settings.FinalRules {
		if strings.EqualFold(rule.Action, "block") {
			for _, ip := range rule.IP { if strings.EqualFold(ip, "geoip:private") { return true } }
		}
	}
	return false
}

func sameJSON(a, b json.RawMessage) bool {
	var left, right any
	ld, rd := json.NewDecoder(bytes.NewReader(a)), json.NewDecoder(bytes.NewReader(b))
	ld.UseNumber()
	rd.UseNumber()
	if ld.Decode(&left) != nil || rd.Decode(&right) != nil { return false }
	lb, le := json.Marshal(left)
	rb, re := json.Marshal(right)
	return le == nil && re == nil && bytes.Equal(lb, rb)
}


func hasNumericZeroDNSQType(settingsRaw json.RawMessage) bool {
	var settings struct {
		Rules []struct { QType json.RawMessage `json:"qType"` } `json:"rules"`
	}
	if len(settingsRaw) == 0 || json.Unmarshal(settingsRaw, &settings) != nil { return false }
	for _, rule := range settings.Rules {
		if bytes.Equal(bytes.TrimSpace(rule.QType), []byte("0")) { return true }
	}
	return false
}


// ValidatePreviewMatches proves that a saved preview is exactly the routing
// policy generated from the verified routing fragment and the supplied current
// panel template. Whitespace/key ordering are ignored; semantic changes are not.
func ValidatePreviewMatches(current Template, generatedRouting, previewRaw []byte) error {
	expected, err := BuildRoutingPreview(current, generatedRouting)
	if err != nil { return fmt.Errorf("rebuild expected 3x-ui preview: %w", err) }
	if !sameJSON(expected.Config, previewRaw) {
		return errors.New("saved preview does not match the current template and verified RouteWeaver routing bundle")
	}
	return nil
}
