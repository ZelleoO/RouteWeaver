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
