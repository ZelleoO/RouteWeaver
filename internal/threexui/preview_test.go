package threexui

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func encodePreviewTestJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestBuildRoutingPreviewPreservesUnmanagedSettings(t *testing.T) {
	template := Template{RawConfig: encodePreviewTestJSON(t, map[string]any{
		"inbounds": []any{map[string]any{"tag": "in-vless", "port": 443}},
		"outbounds": []any{map[string]any{"tag": "direct"}, map[string]any{"tag": "vpn"}, map[string]any{"tag": "block"}},
		"dns": map[string]any{"servers": []string{"1.1.1.1"}},
		"routing": map[string]any{"rules": []any{map[string]any{"type":"field","inboundTag":[]string{"api"},"outboundTag":"api"}}, "balancers": []any{map[string]any{"tag": "existing-balancer"}}, "domainMatcher": "hybrid"},
	})}
	generated := encodePreviewTestJSON(t, map[string]any{"routing": map[string]any{
		"domainStrategy": "IPIfNonMatch",
		"rules": []any{
			map[string]any{"type": "field", "outboundTag": "block", "domain": []string{"geosite:routeweaver_blocked"}},
			map[string]any{"type": "field", "outboundTag": "vpn", "domain": []string{"geosite:routeweaver_blocked_domains"}},
		},
	}})
	preview, err := BuildRoutingPreview(template, generated)
	if err != nil {
		t.Fatal(err)
	}
	if preview.AddedRules != 2 {
		t.Fatalf("added rules = %d, want 2", preview.AddedRules)
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(preview.Config, &result); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"inbounds", "outbounds", "dns"} {
		if _, ok := result[key]; !ok {
			t.Fatalf("unmanaged top-level field %q was lost", key)
		}
	}
	var routing map[string]json.RawMessage
	if err := json.Unmarshal(result["routing"], &routing); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"balancers", "domainMatcher", "rules", "domainStrategy"} {
		if _, ok := routing[key]; !ok {
			t.Fatalf("routing field %q was lost", key)
		}
	}
	if !strings.Contains(string(routing["domainStrategy"]), "IPIfNonMatch") {
		t.Fatalf("generated domain strategy was not applied: %s", routing["domainStrategy"])
	}
}

func TestBuildRoutingPreviewPreservesExistingUserRules(t *testing.T) {
	apiRule := map[string]any{"type": "field", "inboundTag": []string{"api"}, "outboundTag": "api"}
	privateBlock := map[string]any{"type": "field", "outboundTag": "block", "ip": []string{"geoip:private"}}
	bittorrentBlock := map[string]any{"type": "field", "outboundTag": "block", "protocol": []string{"bittorrent"}}
	template := Template{RawConfig: encodePreviewTestJSON(t, map[string]any{
		"outbounds": []any{map[string]any{"tag": "direct"}, map[string]any{"tag": "vpn"}, map[string]any{"tag": "block"}},
		"routing": map[string]any{"rules": []any{apiRule, privateBlock, bittorrentBlock}},
	})}
	generated := encodePreviewTestJSON(t, map[string]any{"routing": map[string]any{
		"domainStrategy": "IPIfNonMatch",
		"rules": []any{map[string]any{"type": "field", "outboundTag": "vpn", "domain": []string{"domain:example.org"}}},
	}})
	preview, err := BuildRoutingPreview(template, generated)
	if err != nil { t.Fatalf("existing user rules should be preserved: %v", err) }
	if preview.PreservedRules != 2 || preview.AddedRules != 1 {
		t.Fatalf("preserved/added rules = %d/%d, want 2/1", preview.PreservedRules, preview.AddedRules)
	}
	var result struct { Routing struct { Rules []json.RawMessage `json:"rules"` } `json:"routing"` }
	if err := json.Unmarshal(preview.Config, &result); err != nil { t.Fatal(err) }
	if len(result.Routing.Rules) != 4 { t.Fatalf("merged rules = %d, want 4: %s", len(result.Routing.Rules), preview.Config) }
	if !isPanelAPIRule(result.Routing.Rules[0]) { t.Fatal("panel API rule was not preserved first") }
	if !sameJSON(result.Routing.Rules[1], encodePreviewTestJSON(t, privateBlock)) { t.Fatal("private-IP block rule was not preserved in its original position") }
	if !sameJSON(result.Routing.Rules[2], encodePreviewTestJSON(t, bittorrentBlock)) { t.Fatal("BitTorrent block rule was not preserved in its original position") }
	var generatedRule struct { OutboundTag string `json:"outboundTag"` }
	if err := json.Unmarshal(result.Routing.Rules[3], &generatedRule); err != nil { t.Fatal(err) }
	if generatedRule.OutboundTag != "vpn" { t.Fatalf("generated rule not appended after existing rules: %s", result.Routing.Rules[3]) }
}

func TestBuildRoutingPreviewRejectsMissingOutboundTag(t *testing.T) {
	template := Template{RawConfig: encodePreviewTestJSON(t, map[string]any{
		"outbounds": []any{map[string]any{"tag": "direct"}},
	})}
	generated := encodePreviewTestJSON(t, map[string]any{"routing": map[string]any{
		"rules": []any{map[string]any{"type": "field", "outboundTag": "vpn"}},
	}})
	_, err := BuildRoutingPreview(template, generated)
	if err == nil || !strings.Contains(err.Error(), "missing outbound tag") {
		t.Fatalf("expected missing outbound rejection, got %v", err)
	}
}

func TestBuildRoutingPreviewRejectsInvalidGeneratedRouting(t *testing.T) {
	template := Template{RawConfig: encodePreviewTestJSON(t, map[string]any{
		"outbounds": []any{map[string]any{"tag": "direct"}},
	})}
	tests := [][]byte{
		[]byte("{broken"),
		encodePreviewTestJSON(t, map[string]any{"routing": map[string]any{"rules": []any{}}}),
		encodePreviewTestJSON(t, map[string]any{"routing": map[string]any{"rules": []any{map[string]any{"type": "field"}}}}),
	}
	for _, generated := range tests {
		if _, err := BuildRoutingPreview(template, generated); err == nil {
			t.Fatalf("invalid routing was accepted: %s", generated)
		}
	}
}

func TestBuildRoutingPreviewRejectsMissingInternalAPIRule(t *testing.T) {
	template := Template{RawConfig: encodePreviewTestJSON(t, map[string]any{
		"outbounds": []any{map[string]any{"tag": "direct"}},
		"dns": map[string]any{"servers": []string{"1.1.1.1"}},
	})}
	generated := encodePreviewTestJSON(t, map[string]any{"routing": map[string]any{
		"domainStrategy": "IPIfNonMatch",
		"rules": []any{map[string]any{"type": "field", "outboundTag": "direct"}},
	}})
	_, err := BuildRoutingPreview(template, generated)
	if err == nil || !strings.Contains(err.Error(), "must be the first existing rule") {
		t.Fatalf("expected refusal without API rule, got %v", err)
	}
}

func TestValidatePreviewForCurrentAcceptsOnlyRoutingChanges(t *testing.T) {
	current := Template{RawConfig: []byte(`{"log":{"loglevel":"warning"},"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"domainStrategy":"AsIs","rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]},"dns":{"servers":["1.1.1.1"]}}`)}
	desired := []byte(`{"log":{"loglevel":"warning"},"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"domainStrategy":"IPIfNonMatch","rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"type":"field","outboundTag":"vpn","domain":["domain:example.com"]}]},"dns":{"servers":["1.1.1.1"]}}`)
	if err := ValidatePreviewForCurrent(current, desired); err != nil { t.Fatalf("valid routing-only preview rejected: %v", err) }
}

func TestValidatePreviewForCurrentRejectsStaleOrUnsafePreview(t *testing.T) {
	current := Template{RawConfig: []byte(`{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`)}
	for _, test := range []struct{name, desired string}{
		{"modified DNS", `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"dns":{"servers":["8.8.8.8"]},"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"vpn"}]}}`},
		{"missing outbound", `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"missing"}]}}`},
		{"empty rules", `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[]}}`},
		{"reordered existing user rules", `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"vpn"},{"outboundTag":"direct"}]}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			base := current
			if test.name == "reordered existing user rules" {
				base.RawConfig = []byte(`{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"direct"}]}}`)
			}
			if err := ValidatePreviewForCurrent(base, []byte(test.desired)); err == nil { t.Fatal("unsafe preview was accepted") }
		})
	}
}


func TestBuildRoutingPreviewPreservesInternalAPIRule(t *testing.T) {
	apiRule := map[string]any{"type":"field","inboundTag":[]string{"api"},"outboundTag":"api"}
	template := Template{RawConfig: encodePreviewTestJSON(t, map[string]any{
		"outbounds": []any{map[string]any{"tag":"direct"},map[string]any{"tag":"vpn"}},
		"routing": map[string]any{"rules":[]any{apiRule}},
	})}
	generated := encodePreviewTestJSON(t, map[string]any{"routing":map[string]any{
		"rules":[]any{map[string]any{"type":"field","outboundTag":"vpn","domain":[]string{"domain:example.com"}}},
	}})
	preview, err := BuildRoutingPreview(template, generated)
	if err != nil { t.Fatal(err) }
	var cfg struct { Routing struct { Rules []json.RawMessage `json:"rules"` } `json:"routing"` }
	if err := json.Unmarshal(preview.Config,&cfg); err != nil { t.Fatal(err) }
	if len(cfg.Routing.Rules)!=2 || !isPanelAPIRule(cfg.Routing.Rules[0]) { t.Fatalf("internal API rule was not preserved first: %s",preview.Config) }
}

func TestBuildRoutingPreviewRejectsPrivateFinalRuleConflict(t *testing.T) {
	template := Template{RawConfig: encodePreviewTestJSON(t,map[string]any{
		"outbounds":[]any{
			map[string]any{"tag":"direct","protocol":"freedom","settings":map[string]any{"finalRules":[]any{map[string]any{"action":"block","ip":[]string{"geoip:private"}}}}},
			map[string]any{"tag":"block","protocol":"blackhole"},
			map[string]any{"tag":"vpn"},
		},
	})}
	generated := encodePreviewTestJSON(t,map[string]any{"routing":map[string]any{"rules":[]any{
		map[string]any{"ruleTag":"rw-private-domains","outboundTag":"direct"},
		map[string]any{"ruleTag":"rw-private-ip","outboundTag":"direct"},
	}}})
	if _,err:=BuildRoutingPreview(template,generated); err==nil || !strings.Contains(err.Error(),"non-BLOCK outbound") { t.Fatalf("expected private finalRules conflict, got %v",err) }
}


func TestBuildRoutingPreviewAllowsPrivateFinalRuleWithBlockProfile(t *testing.T) {
	template := Template{RawConfig: encodePreviewTestJSON(t,map[string]any{
		"outbounds":[]any{
			map[string]any{"tag":"direct","protocol":"freedom","settings":map[string]any{"finalRules":[]any{map[string]any{"action":"block","ip":[]string{"geoip:private"}}}}},
			map[string]any{"tag":"block","protocol":"blackhole"},
			map[string]any{"tag":"vpn","protocol":"vless"},
		},
		"routing":map[string]any{"rules":[]any{
			map[string]any{"type":"field","inboundTag":[]string{"api"},"outboundTag":"api"},
			map[string]any{"type":"field","outboundTag":"block","ip":[]string{"geoip:private"}},
		}},
	})}
	generated := encodePreviewTestJSON(t,map[string]any{"routing":map[string]any{"rules":[]any{
		map[string]any{"ruleTag":"rw-private-domains","outboundTag":"block"},
		map[string]any{"ruleTag":"rw-private-ip","outboundTag":"block"},
		map[string]any{"ruleTag":"rw-default-direct","outboundTag":"direct"},
	}}})
	if _,err:=BuildRoutingPreview(template,generated); err!=nil { t.Fatalf("server-side private BLOCK profile should preserve compatible finalRules: %v",err) }
}

func TestBuildRoutingPreviewRejectsServerBlockWithoutLeadingPrivateGuard(t *testing.T) {
	template := Template{RawConfig: encodePreviewTestJSON(t,map[string]any{
		"outbounds":[]any{
			map[string]any{"tag":"direct","protocol":"freedom"},
			map[string]any{"tag":"block","protocol":"blackhole"},
			map[string]any{"tag":"vpn","protocol":"vless"},
		},
		"routing":map[string]any{"rules":[]any{map[string]any{"type":"field","inboundTag":[]string{"api"},"outboundTag":"api"}}},
	})}
	generated := encodePreviewTestJSON(t,map[string]any{"routing":map[string]any{"rules":[]any{
		map[string]any{"ruleTag":"rw-private-domains","outboundTag":"block"},
		map[string]any{"ruleTag":"rw-private-ip","outboundTag":"block"},
	}}})
	if _,err:=BuildRoutingPreview(template,generated); err==nil || !strings.Contains(err.Error(),"requires the existing geoip:private BLOCK rule") {
		t.Fatalf("server-side private BLOCK must fail closed without the leading operator guard, got %v",err)
	}
}

func TestBuildRoutingPreviewRejectsPanelRewrittenDNSQTypeZero(t *testing.T) {
	template := Template{RawConfig: encodePreviewTestJSON(t,map[string]any{
		"outbounds":[]any{
			map[string]any{"tag":"direct"},
			map[string]any{"tag":"dns-out","protocol":"dns","settings":map[string]any{"rules":[]any{map[string]any{"action":"drop","qType":0}}}},
		},
	})}
	generated := encodePreviewTestJSON(t,map[string]any{"routing":map[string]any{"rules":[]any{map[string]any{"outboundTag":"direct"}}}})
	if _,err:=BuildRoutingPreview(template,generated); err==nil || !strings.Contains(err.Error(),"qType 0") { t.Fatalf("expected non-reversible DNS rewrite refusal, got %v",err) }
}


func TestValidatePreviewMatchesVerifiedRouting(t *testing.T) {
	current := Template{RawConfig: []byte(`{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`)}
	generated := []byte(`{"routing":{"rules":[{"type":"field","outboundTag":"vpn","domain":["domain:example.com"]}]}}`)
	expected, err := BuildRoutingPreview(current, generated)
	if err != nil { t.Fatal(err) }
	if err := ValidatePreviewMatches(current, generated, expected.Config); err != nil { t.Fatalf("valid preview rejected: %v", err) }
	tampered := bytes.Replace(expected.Config, []byte("example.com"), []byte("evil.example"), 1)
	if err := ValidatePreviewMatches(current, generated, tampered); err == nil { t.Fatal("tampered preview was accepted") }
}

 
func TestBuildRoutingPreviewRejectsGeneratedDNSUntilAdapterSupportsIt(t *testing.T) {
	template := Template{RawConfig: []byte(`{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`)}
	generated := []byte(`{"dns":{"tag":"routeweaver-dns","servers":["https://1.1.1.1/dns-query"]},"routing":{"rules":[{"inboundTag":["routeweaver-dns"],"outboundTag":"vpn"}]}}`)
	if _, err := BuildRoutingPreview(template, generated); err == nil || !strings.Contains(err.Error(), "refusing to silently omit the DNS config") {
		t.Fatalf("expected explicit DNS preview refusal, got %v", err)
	}
}


func TestValidatePreviewForCurrentAcceptsPreservedOperatorRules(t *testing.T) {
	current := Template{RawConfig: []byte(`{"outbounds":[{"tag":"direct"},{"tag":"vpn"},{"tag":"block"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"type":"field","outboundTag":"block","ip":["geoip:private"]},{"type":"field","outboundTag":"block","protocol":["bittorrent"]}]}}`)}
	desired := []byte(`{"outbounds":[{"tag":"direct"},{"tag":"vpn"},{"tag":"block"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"type":"field","outboundTag":"block","ip":["geoip:private"]},{"type":"field","outboundTag":"block","protocol":["bittorrent"]},{"type":"field","outboundTag":"vpn","domain":["domain:example.org"]}]}}`)
	if err := ValidatePreviewForCurrent(current, desired); err != nil {
		t.Fatalf("unchanged existing rules followed by RouteWeaver rules should be accepted: %v", err)
	}
	tampered := []byte(`{"outbounds":[{"tag":"direct"},{"tag":"vpn"},{"tag":"block"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"type":"field","outboundTag":"direct","ip":["geoip:private"]},{"type":"field","outboundTag":"block","protocol":["bittorrent"]},{"type":"field","outboundTag":"vpn","domain":["domain:example.org"]}]}}`)
	if err := ValidatePreviewForCurrent(current, tampered); err == nil {
		t.Fatal("modified existing private-IP rule was accepted")
	}
}


func TestValidatePreviewForCurrentRequiresLeadingPrivateGuardForServerBlockProfile(t *testing.T) {
	outbounds := \`"outbounds":[{"tag":"direct","protocol":"freedom"},{"tag":"block","protocol":"blackhole"},{"tag":"vpn","protocol":"vless"}]\`
	api := \`{"type":"field","inboundTag":["api"],"outboundTag":"api"}\`
	privateGuard := \`{"type":"field","outboundTag":"block","ip":["geoip:private"]}\`
	privateDomain := \`{"ruleTag":"rw-private-domains","outboundTag":"block"}\`
	privateIP := \`{"ruleTag":"rw-private-ip","outboundTag":"block"}\`
	defaultRule := \`{"ruleTag":"rw-default-direct","outboundTag":"direct"}\`

	withoutGuard := Template{RawConfig: []byte(\`{\`+outbounds+\`,"routing":{"rules":[\`+api+\`]}}\`)}
	unsafe := []byte(\`{\`+outbounds+\`,"routing":{"rules":[\`+api+\`,\`+privateDomain+\`,\`+privateIP+\`,\`+defaultRule+\`]}}\`)
	if err := ValidatePreviewForCurrent(withoutGuard, unsafe); err == nil || !strings.Contains(err.Error(), "requires the existing geoip:private BLOCK rule") {
		t.Fatalf("server-side private BLOCK must fail without leading guard, got %v", err)
	}

	withGuard := Template{RawConfig: []byte(\`{\`+outbounds+\`,"routing":{"rules":[\`+api+\`,\`+privateGuard+\`]}}\`)}
	safe := []byte(\`{\`+outbounds+\`,"routing":{"rules":[\`+api+\`,\`+privateGuard+\`,\`+privateDomain+\`,\`+privateIP+\`,\`+defaultRule+\`]}}\`)
	if err := ValidatePreviewForCurrent(withGuard, safe); err != nil {
		t.Fatalf("server-side private BLOCK with leading guard should be accepted: %v", err)
	}
}

func TestBuildRoutingPreviewRejectsDuplicateInternalAPIRule(t *testing.T) {
	apiRule := map[string]any{"type": "field", "inboundTag": []string{"api"}, "outboundTag": "api"}
	template := Template{RawConfig: encodePreviewTestJSON(t, map[string]any{
		"outbounds": []any{map[string]any{"tag": "direct"}, map[string]any{"tag": "vpn"}},
		"routing": map[string]any{"rules": []any{apiRule, apiRule}},
	})}
	generated := encodePreviewTestJSON(t, map[string]any{"routing": map[string]any{
		"rules": []any{map[string]any{"type": "field", "outboundTag": "vpn"}},
	}})
	if _, err := BuildRoutingPreview(template, generated); err == nil || !strings.Contains(err.Error(), "duplicate 3x-ui internal API") {
		t.Fatalf("expected duplicate API rule rejection, got %v", err)
	}
}
