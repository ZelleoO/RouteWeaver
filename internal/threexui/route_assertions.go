package threexui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/ZelleoO/RouteWeaver/internal/routing"
)

const maxRouteAssertions = 128

// RouteAssertion describes one expected decision from the active Xray router.
// Exactly one of Domain or IP must be set. Every assertion must match an
// explicit routing rule; an unmatched destination is not accepted as a pass.
type RouteAssertion struct {
	InboundTag          string `json:"inboundTag,omitempty"`
	Domain              string `json:"domain,omitempty"`
	IP                  string `json:"ip,omitempty"`
	Port                int    `json:"port,omitempty"`
	Network             string `json:"network,omitempty"`
	Protocol            string `json:"protocol,omitempty"`
	Email               string `json:"email,omitempty"`
	ExpectedOutboundTag string `json:"expectedOutboundTag"`
}

func (a RouteAssertion) request() RouteTestRequest {
	port := a.Port
	if port == 0 { port = 443 }
	network := a.Network
	if strings.TrimSpace(network) == "" { network = "tcp" }
	return RouteTestRequest{
		InboundTag:a.InboundTag, Domain:a.Domain, IP:a.IP, Port:port,
		Network:network, Protocol:a.Protocol, Email:a.Email,
	}
}

// ValidateRouteAssertionsForTemplate rejects malformed assertions and
// expected outbound tags that do not exist before any backup or panel write.
func ValidateRouteAssertionsForTemplate(assertions []RouteAssertion, rawConfig []byte) error {
	if len(assertions) == 0 { return nil }
	if len(assertions) > maxRouteAssertions {
		return fmt.Errorf("route assertion count exceeds limit %d", maxRouteAssertions)
	}
	var shape struct {
		Outbounds []struct { Tag string `json:"tag"` } `json:"outbounds"`
	}
	if err := json.Unmarshal(rawConfig, &shape); err != nil || len(shape.Outbounds) == 0 {
		return errors.New("cannot validate route assertions against an invalid outbound list")
	}
	available := make(map[string]bool, len(shape.Outbounds))
	for _, outbound := range shape.Outbounds {
		if outbound.Tag != "" { available[outbound.Tag] = true }
	}
	for i, assertion := range assertions {
		if (strings.TrimSpace(assertion.Domain) == "") == (strings.TrimSpace(assertion.IP) == "") {
			return fmt.Errorf("route assertion %d must specify exactly one domain or IP", i+1)
		}
		if assertion.Domain != "" {
			if strings.TrimSpace(assertion.Domain) != assertion.Domain {
				return fmt.Errorf("route assertion %d domain contains surrounding whitespace", i+1)
			}
			if _, err := routing.NormalizeDomain(assertion.Domain); err != nil {
				return fmt.Errorf("route assertion %d has an invalid domain: %w", i+1, err)
			}
		}
		if assertion.IP != "" {
			if _, err := netip.ParseAddr(assertion.IP); err != nil {
				return fmt.Errorf("route assertion %d has an invalid IP", i+1)
			}
		}
		if assertion.Port < 0 || assertion.Port > 65535 {
			return fmt.Errorf("route assertion %d port must be between 0 and 65535", i+1)
		}
		network := strings.ToLower(strings.TrimSpace(assertion.Network))
		if network != "" && network != "tcp" && network != "udp" {
			return fmt.Errorf("route assertion %d network must be tcp or udp", i+1)
		}
		if strings.TrimSpace(assertion.ExpectedOutboundTag) == "" {
			return fmt.Errorf("route assertion %d expectedOutboundTag is required", i+1)
		}
		if !available[assertion.ExpectedOutboundTag] {
			return fmt.Errorf("route assertion %d references missing outbound tag %q", i+1, assertion.ExpectedOutboundTag)
		}
	}
	return nil
}

// VerifyRouteAssertions asks the active Xray RoutingService to evaluate each
// destination. It never opens a connection to the destination.
func VerifyRouteAssertions(ctx context.Context, client *Client, assertions []RouteAssertion) error {
	if len(assertions) == 0 { return nil }
	for i, assertion := range assertions {
		result, err := client.TestRoute(ctx, assertion.request())
		if err != nil {
			return fmt.Errorf("route assertion %d live query failed: %w", i+1, err)
		}
		if !result.Matched {
			return fmt.Errorf("route assertion %d did not match an explicit rule (expected outbound %q)", i+1, assertion.ExpectedOutboundTag)
		}
		if result.OutboundTag != assertion.ExpectedOutboundTag {
			destination := assertion.Domain
			if destination == "" { destination = assertion.IP }
			return fmt.Errorf("route assertion %d for %q expected outbound %q, got %q", i+1, destination, assertion.ExpectedOutboundTag, result.OutboundTag)
		}
	}
	return nil
}


// RouteBaseline captures the active router's decisions before a guarded
// update. It is used only to prove that a rollback restored the prior routing
// behavior as well as the stored template and process state.
type RouteBaseline struct {
	Request RouteTestRequest
	Result  RouteTestResult
}

// CaptureRouteBaseline queries the current active router before any backup or
// write. A failed query aborts the transaction before changing panel state.
func CaptureRouteBaseline(ctx context.Context, client *Client, assertions []RouteAssertion) ([]RouteBaseline, error) {
	if len(assertions) == 0 { return nil, nil }
	baseline := make([]RouteBaseline, 0, len(assertions))
	for i, assertion := range assertions {
		request := assertion.request()
		result, err := client.TestRoute(ctx, request)
		if err != nil {
			return nil, fmt.Errorf("route baseline %d could not be captured: %w", i+1, err)
		}
		result.GroupTags = append([]string(nil), result.GroupTags...)
		baseline = append(baseline, RouteBaseline{Request:request,Result:result})
	}
	return baseline, nil
}

// VerifyRouteBaseline confirms that rollback restored the same active routing
// decisions observed before the transaction.
func VerifyRouteBaseline(ctx context.Context, client *Client, baseline []RouteBaseline) error {
	for i, entry := range baseline {
		result, err := client.TestRoute(ctx, entry.Request)
		if err != nil {
			return fmt.Errorf("route baseline %d verification failed: %w", i+1, err)
		}
		if result.Matched != entry.Result.Matched ||
			result.OutboundTag != entry.Result.OutboundTag ||
			!sameStrings(result.GroupTags, entry.Result.GroupTags) {
			return fmt.Errorf("route baseline %d changed after rollback (matched %t/%t, outbound %q/%q)",
				i+1, entry.Result.Matched, result.Matched, entry.Result.OutboundTag, result.OutboundTag)
		}
	}
	return nil
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) { return false }
	for i := range a { if a[i] != b[i] { return false } }
	return true
}
