package threexui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"io"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/ZelleoO/RouteWeaver/internal/routing"
)

// RouteTestRequest describes a synthetic destination evaluated by the running
// Xray router through the pinned 3x-ui routeTest API.
type RouteTestRequest struct {
	InboundTag string
	Domain     string
	IP         string
	Port       int
	Network    string
	Protocol   string
	Email      string
}

// RouteTestResult is returned by the live Xray RoutingService, not inferred
// from the panel's stored template.
type RouteTestResult struct {
	Matched     bool     `json:"matched"`
	OutboundTag string   `json:"outboundTag"`
	GroupTags   []string `json:"groupTags,omitempty"`
}

// TestRoute asks the running Xray core which outbound its active router picks.
// It does not send traffic to the destination and does not mutate panel state.
func (c *Client) TestRoute(ctx context.Context, input RouteTestRequest) (RouteTestResult, error) {
	if c == nil || c.baseURL == nil { return RouteTestResult{}, errors.New("3x-ui client is required") }
	hasDomain := strings.TrimSpace(input.Domain) != ""
	hasIP := strings.TrimSpace(input.IP) != ""
	if hasDomain == hasIP {
		return RouteTestResult{}, errors.New("route test requires exactly one domain or IP")
	}
	if hasDomain {
		if strings.TrimSpace(input.Domain) != input.Domain { return RouteTestResult{}, errors.New("route test domain contains surrounding whitespace") }
		normalized, err := routing.NormalizeDomain(input.Domain)
		if err != nil { return RouteTestResult{}, errors.New("route test domain is invalid") }
		input.Domain = normalized
	}
	if input.Port < 0 || input.Port > 65535 {
		return RouteTestResult{}, errors.New("route test port must be between 0 and 65535")
	}
	network := strings.ToLower(strings.TrimSpace(input.Network))
	if network == "" { network = "tcp" }
	if network != "tcp" && network != "udp" {
		return RouteTestResult{}, errors.New("route test network must be tcp or udp")
	}
	if input.IP != "" {
		addr, err := netip.ParseAddr(input.IP)
		if err != nil { return RouteTestResult{}, errors.New("route test IP is invalid") }
		input.IP = addr.String()
	}
	form := url.Values{}
	form.Set("inboundTag", input.InboundTag)
	form.Set("domain", input.Domain)
	form.Set("ip", input.IP)
	form.Set("port", strconv.Itoa(input.Port))
	form.Set("network", network)
	form.Set("protocol", input.Protocol)
	form.Set("email", input.Email)

	endpoint := *c.baseURL
	endpoint.Path = path.Join(endpoint.Path, "panel", "api", "xray", "routeTest")
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), strings.NewReader(form.Encode()))
	if err != nil { return RouteTestResult{}, errors.New("create 3x-ui route test request failed") }
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Authorization", "Bearer "+c.token)
	response, err := c.http.Do(request)
	if err != nil { return RouteTestResult{}, errors.New("3x-ui live route test request failed") }
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK { return RouteTestResult{}, fmt.Errorf("3x-ui route test returned HTTP status %d", response.StatusCode) }
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil || len(body) > maxResponseBytes { return RouteTestResult{}, errors.New("3x-ui route test response is unreadable or oversized") }
	var envelope apiEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil || !envelope.Success {
		return RouteTestResult{}, errors.New("3x-ui rejected the live route test")
	}
	var wire struct {
		Matched *bool `json:"matched"`
		OutboundTag string `json:"outboundTag"`
		GroupTags []string `json:"groupTags"`
	}
	if len(envelope.Object) == 0 || string(envelope.Object) == "null" ||
		json.Unmarshal(envelope.Object, &wire) != nil || wire.Matched == nil {
		return RouteTestResult{}, errors.New("3x-ui returned an invalid live route test result")
	}
	result := RouteTestResult{Matched:*wire.Matched, OutboundTag:wire.OutboundTag, GroupTags:wire.GroupTags}
	if result.Matched && strings.TrimSpace(result.OutboundTag) == "" {
		return RouteTestResult{}, errors.New("3x-ui route test reported a match without an outbound tag")
	}
	if !result.Matched && result.OutboundTag != "" {
		return RouteTestResult{}, errors.New("3x-ui route test returned an outbound tag without a matching rule")
	}
	return result, nil
}
