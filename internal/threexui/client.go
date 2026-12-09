package threexui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

const maxResponseBytes = 4 << 20

// Client reads the Xray template from a 3x-ui panel. The first adapter
// milestone is deliberately read-only; no method in this package writes
// configuration or restarts Xray.
type Client struct {
	baseURL *url.URL
	token   string
	http    *http.Client
}

type Template struct {
	RawConfig       []byte
	InboundCount    int
	OutboundTags    []string
	RoutingRuleCount int
	OutboundTestURL string
}

type apiEnvelope struct {
	Success bool            `json:"success"`
	Object  json.RawMessage `json:"obj"`
}

type xraySettingsObject struct {
	XraySetting     string `json:"xraySetting"`
	OutboundTestURL string `json:"outboundTestUrl"`
}

type xrayConfigShape struct {
	Inbounds  []json.RawMessage `json:"inbounds"`
	Outbounds []struct {
		Tag string `json:"tag"`
	} `json:"outbounds"`
	Routing struct {
		Rules []json.RawMessage `json:"rules"`
	} `json:"routing"`
}

// NewClient requires HTTPS and a non-empty Bearer token. A custom HTTP client
// may be supplied for tests or enterprise trust stores; redirects are always
// disabled so credentials cannot be forwarded to another origin.
func NewClient(baseURL, token string, httpClient *http.Client) (*Client, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("3x-ui API token is required")
	}
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("3x-ui base URL must be HTTPS without credentials, query, or fragment")
	}
	if parsed.Opaque != "" {
		return nil, errors.New("3x-ui base URL must be hierarchical")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	} else {
		clone := *httpClient
		if clone.Timeout <= 0 {
			clone.Timeout = 15 * time.Second
		}
		if clone.Transport != nil {
			transport, ok := clone.Transport.(*http.Transport)
			if !ok {
				return nil, errors.New("custom 3x-ui HTTP transport must be a standard net/http Transport")
			}
			transport = transport.Clone()
			if transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify {
				return nil, errors.New("3x-ui TLS certificate verification cannot be disabled")
			}
			clone.Transport = transport
		}
		httpClient = &clone
	}
	httpClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Client{baseURL: parsed, token: token, http: httpClient}, nil
}

// GetXrayTemplate fetches and validates the current full Xray JSON template.
// RawConfig may contain client credentials; callers must keep it in memory or
// store it only in a permission-restricted backup. Never log or print it.
func (c *Client) GetXrayTemplate(ctx context.Context) (Template, error) {
	endpoint := *c.baseURL
	endpoint.Path = path.Join(endpoint.Path, "panel", "api", "xray") + "/"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), nil)
	if err != nil {
		return Template{}, fmt.Errorf("create 3x-ui request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.token)
	response, err := c.http.Do(request)
	if err != nil {
		return Template{}, fmt.Errorf("request 3x-ui Xray template: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Template{}, fmt.Errorf("3x-ui returned HTTP status %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return Template{}, fmt.Errorf("read 3x-ui response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return Template{}, errors.New("3x-ui response exceeds the 4 MiB safety limit")
	}
	var envelope apiEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return Template{}, errors.New("3x-ui returned an invalid API response")
	}
	if !envelope.Success {
		return Template{}, errors.New("3x-ui rejected the Xray template request")
	}
	var object xraySettingsObject
	if len(envelope.Object) == 0 || string(envelope.Object) == "null" ||
		json.Unmarshal(envelope.Object, &object) != nil || strings.TrimSpace(object.XraySetting) == "" {
		return Template{}, errors.New("3x-ui response does not contain obj.xraySetting")
	}
	raw := []byte(object.XraySetting)
	var shape xrayConfigShape
	if err := json.Unmarshal(raw, &shape); err != nil {
		return Template{}, errors.New("3x-ui returned an invalid Xray JSON template")
	}
	var topLevel map[string]json.RawMessage
	if err := json.Unmarshal(raw, &topLevel); err != nil || topLevel == nil {
		return Template{}, errors.New("3x-ui Xray template must be a JSON object")
	}
	if _, exists := topLevel["outbounds"]; !exists || shape.Outbounds == nil {
		return Template{}, errors.New("3x-ui Xray template has no valid outbounds array")
	}
	seen := make(map[string]struct{}, len(shape.Outbounds))
	tags := make([]string, 0, len(shape.Outbounds))
	for _, outbound := range shape.Outbounds {
		if strings.TrimSpace(outbound.Tag) == "" {
			return Template{}, errors.New("3x-ui Xray template contains an outbound without a tag")
		}
		if _, exists := seen[outbound.Tag]; exists {
			return Template{}, fmt.Errorf("3x-ui Xray template contains duplicate outbound tag %q", outbound.Tag)
		}
		seen[outbound.Tag] = struct{}{}
		tags = append(tags, outbound.Tag)
	}
	if rawInbounds, exists := topLevel["inbounds"]; exists && string(rawInbounds) != "null" && shape.Inbounds == nil {
		return Template{}, errors.New("3x-ui Xray template has an invalid inbounds array")
	}
	if rawRouting, exists := topLevel["routing"]; exists && string(rawRouting) != "null" {
		var routing map[string]json.RawMessage
		if err := json.Unmarshal(rawRouting, &routing); err != nil || routing == nil {
			return Template{}, errors.New("3x-ui Xray template has invalid routing settings")
		}
		if rawRules, hasRules := routing["rules"]; hasRules {
			if shape.Routing.Rules == nil && string(rawRules) != "[]" {
				return Template{}, errors.New("3x-ui Xray template has invalid routing.rules")
			}
		}
	}
	return Template{
		RawConfig: append([]byte(nil), raw...),
		InboundCount: len(shape.Inbounds),
		OutboundTags: tags,
		RoutingRuleCount: len(shape.Routing.Rules),
		OutboundTestURL: object.OutboundTestURL,
	}, nil
}

