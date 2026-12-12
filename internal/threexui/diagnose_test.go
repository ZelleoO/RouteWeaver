package threexui

import (
	"encoding/json"
	"testing"
)

func TestDiagnoseTemplateReportsAllCompatibilityBlockers(t *testing.T) {
	raw := []byte(`{
		"outbounds":[
			{"tag":"direct","settings":{"finalRules":[{"action":"block","ip":["geoip:private"]}]}},
			{"tag":"dns-out","protocol":"dns","settings":{"rules":[{"action":"drop","qType":0}]}},
			{"tag":"dns-out","protocol":"dns"}
		],
		"routing":{"rules":[
			{"type":"field","outboundTag":"direct","domain":["domain:example.org"]},
			{"type":"field","inboundTag":["api"],"outboundTag":"api"}
		]}
	}`)
	findings, err := DiagnoseTemplate(Template{RawConfig: raw})
	if err != nil { t.Fatal(err) }
	codes := map[string]bool{}
	for _, finding := range findings { codes[finding.Code] = true }
		for _, finding := range findings {
		if finding.Code == "PRIVATE_FINAL_BLOCK_PRESENT" && finding.Level != "WARNING" {
			t.Errorf("private finalRules should be profile-dependent warning, got level %q", finding.Level)
		}
	}
for _, code := range []string{"OUTBOUND_TAG_DUPLICATE","PRIVATE_FINAL_BLOCK_PRESENT","DNS_QTYPE_ZERO_REWRITE","UNMANAGED_ROUTING_RULE","API_RULE_NOT_FIRST"} {
		if !codes[code] { t.Errorf("missing diagnostic %s: %#v", code, findings) }
	}
}

func TestDiagnoseTemplateReportsMissingAPIAndOutboundTag(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"outbounds":[]any{map[string]any{"protocol":"freedom"}},"routing":map[string]any{"rules":[]any{}}})
	findings, err := DiagnoseTemplate(Template{RawConfig: raw})
	if err != nil { t.Fatal(err) }
	codes := map[string]bool{}
	for _, finding := range findings { codes[finding.Code] = true }
	for _, code := range []string{"OUTBOUND_TAG_MISSING","API_RULE_MISSING"} {
		if !codes[code] { t.Errorf("missing diagnostic %s: %#v", code, findings) }
	}
}

func TestDiagnoseTemplateCleanAPIOnlyRule(t *testing.T) {
	raw := []byte(`{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`)
	findings, err := DiagnoseTemplate(Template{RawConfig: raw})
	if err != nil { t.Fatal(err) }
	if len(findings) != 0 { t.Fatalf("unexpected findings: %#v", findings) }
}
