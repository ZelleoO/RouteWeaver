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
}

type Preview struct {
	Config          []byte
	AddedRules      int
	OutboundTags    []string
}

// BuildRoutingPreview returns a full Xray config with RouteWeaver rules inserted.
// It is strictly offline and never writes to the panel. Existing non-empty user
// routing rules are rejected rather than overwritten or silently reordered.
func BuildRoutingPreview(template Template, generatedRouting []byte) (Preview, error) {
	if len(template.RawConfig) == 0 {
		return Preview{}, errors.New("3x-ui template is empty")
	}
	var current map[string]json.RawMessage
	if err := json.Unmarshal(template.RawConfig, &current); err != nil || current == nil {
		return Preview{}, errors.New("3x-ui template is not a valid JSON object")
	}
	var currentOutbounds []struct {
		Tag string `json:"tag"`
	}
	if raw, ok := current["outbounds"]; !ok || json.Unmarshal(raw, &currentOutbounds) != nil || currentOutbounds == nil {
		return Preview{}, errors.New("3x-ui template has no valid outbounds array")
	}
	available := make(map[string]struct{}, len(currentOutbounds))
	tags := make([]string, 0, len(currentOutbounds))
	for _, outbound := range currentOutbounds {
		if strings.TrimSpace(outbound.Tag) == "" {
			return Preview{}, errors.New("3x-ui template contains an outbound without a tag")
		}
		if _, exists := available[outbound.Tag]; exists {
			return Preview{}, fmt.Errorf("3x-ui template contains duplicate outbound tag %q", outbound.Tag)
		}
		available[outbound.Tag] = struct{}{}
		tags = append(tags, outbound.Tag)
	}

	var fragment routingFragment
	if err := json.Unmarshal(generatedRouting, &fragment); err != nil {
		return Preview{}, errors.New("generated RouteWeaver routing fragment is invalid JSON")
	}
	if len(fragment.Routing.Rules) == 0 {
		return Preview{}, errors.New("generated RouteWeaver routing fragment contains no rules")
	}
	for i, rawRule := range fragment.Routing.Rules {
		var rule struct {
			OutboundTag string `json:"outboundTag"`
		}
		if err := json.Unmarshal(rawRule, &rule); err != nil || strings.TrimSpace(rule.OutboundTag) == "" {
			return Preview{}, fmt.Errorf("generated routing rule %d has no valid outboundTag", i)
		}
		if _, exists := available[rule.OutboundTag]; !exists {
			return Preview{}, fmt.Errorf("generated routing rule %d references missing outbound tag %q", i, rule.OutboundTag)
		}
	}

	routing := make(map[string]json.RawMessage)
	if raw, exists := current["routing"]; exists && string(raw) != "null" {
		if err := json.Unmarshal(raw, &routing); err != nil || routing == nil {
			return Preview{}, errors.New("existing Xray routing settings are invalid")
		}
	}
	if rawRules, exists := routing["rules"]; exists {
		var existing []json.RawMessage
		if err := json.Unmarshal(rawRules, &existing); err != nil {
			return Preview{}, errors.New("existing Xray routing.rules is invalid")
		}
		if len(existing) > 0 {
			return Preview{}, errors.New("existing Xray routing rules are present; refusing to overwrite or reorder user rules")
		}
	}
	rulesJSON, err := json.Marshal(fragment.Routing.Rules)
	if err != nil {
		return Preview{}, fmt.Errorf("encode generated routing rules: %w", err)
	}
	routing["rules"] = rulesJSON
	if fragment.Routing.DomainStrategy != "" {
		strategyJSON, err := json.Marshal(fragment.Routing.DomainStrategy)
		if err != nil {
			return Preview{}, fmt.Errorf("encode generated domain strategy: %w", err)
		}
		routing["domainStrategy"] = strategyJSON
	}
	routingJSON, err := json.Marshal(routing)
	if err != nil {
		return Preview{}, fmt.Errorf("encode merged Xray routing settings: %w", err)
	}
	current["routing"] = routingJSON
	output, err := json.MarshalIndent(current, "", "  ")
	if err != nil {
		return Preview{}, fmt.Errorf("encode Xray preview: %w", err)
	}
	output = append(output, '\n')
	if !json.Valid(output) || bytes.TrimSpace(output)[0] != '{' {
		return Preview{}, errors.New("generated Xray preview failed JSON validation")
	}
	return Preview{Config: output, AddedRules: len(fragment.Routing.Rules), OutboundTags: tags}, nil
}


// ValidatePreviewForCurrent ensures a saved preview is still based on the
// exact live template: only routing.rules and routing.domainStrategy may
// differ. It also refuses existing user rules and validates every outbound
// reference before any backup or remote write occurs.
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
	if raw := desired["routing"]; len(raw) == 0 || json.Unmarshal(raw, &desiredRouting) != nil || desiredRouting == nil {
		return errors.New("preview has no valid routing object")
	}
	if raw := beforeRouting["rules"]; len(raw) > 0 {
		var rules []json.RawMessage
		if err := json.Unmarshal(raw, &rules); err != nil { return errors.New("current panel routing rules are invalid") }
		if len(rules) > 0 { return errors.New("existing user routing rules are present; refusing to apply preview") }
	}
	var newRules []json.RawMessage
	if raw := desiredRouting["rules"]; len(raw) == 0 || json.Unmarshal(raw, &newRules) != nil || len(newRules) == 0 {
		return errors.New("preview must contain non-empty routing.rules")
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
	var outbounds []struct { Tag string `json:"tag"` }
	if err := json.Unmarshal(before["outbounds"], &outbounds); err != nil || outbounds == nil { return errors.New("current panel outbounds are invalid") }
	available := make(map[string]bool, len(outbounds))
	for _, outbound := range outbounds { if outbound.Tag == "" || available[outbound.Tag] { return errors.New("current panel contains invalid or duplicate outbound tags") }; available[outbound.Tag] = true }
	for i, raw := range newRules {
		var rule struct { OutboundTag string `json:"outboundTag"` }
		if err := json.Unmarshal(raw, &rule); err != nil || rule.OutboundTag == "" || !available[rule.OutboundTag] {
			return fmt.Errorf("preview rule %d references an invalid or unavailable outbound tag", i)
		}
	}
	return nil
}

func sameJSON(a, b json.RawMessage) bool {
	var left, right any
	ld, rd := json.NewDecoder(bytes.NewReader(a)), json.NewDecoder(bytes.NewReader(b))
	ld.UseNumber(); rd.UseNumber()
	if ld.Decode(&left) != nil || rd.Decode(&right) != nil { return false }
	lb, le := json.Marshal(left); rb, re := json.Marshal(right)
	return le == nil && re == nil && bytes.Equal(lb, rb)
}
