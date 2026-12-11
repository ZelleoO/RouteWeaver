package threexui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"time"
)

const maxResponseBytes = 4 << 20

// Client communicates with the documented 3x-ui Xray settings API. Mutating
// methods are low-level primitives; Apply wraps them in backup, verification,
// runtime health checks, and rollback.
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
	XraySetting     json.RawMessage `json:"xraySetting"`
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

// isLoopbackHTTPHost reports whether an HTTP panel URL names an explicitly
// local endpoint. Hostnames other than localhost are never accepted for HTTP.
func isLoopbackHTTPHost(host string) bool {
	if address, err := netip.ParseAddr(host); err == nil {
		return address.IsLoopback()
	}
	return strings.EqualFold(host, "localhost")
}

// loopbackHTTPDialContext pins localhost to a resolved loopback IP and never
// uses an HTTP proxy. This prevents a modified hosts file or DNS response from
// turning the HTTP exception into a remote cleartext connection.
func loopbackHTTPDialContext(host string) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		_, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errors.New("3x-ui loopback HTTP dial target is invalid")
		}
		var addresses []netip.Addr
		if parsed, parseErr := netip.ParseAddr(host); parseErr == nil {
			addresses = []netip.Addr{parsed}
		} else {
			resolved, resolveErr := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if resolveErr != nil {
				return nil, errors.New("3x-ui localhost resolution failed")
			}
			addresses = resolved
		}
		for _, candidate := range addresses {
			if !candidate.IsLoopback() {
				continue
			}
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(candidate.String(), port))
			if dialErr == nil {
				return conn, nil
			}
		}
		return nil, errors.New("3x-ui HTTP connections are restricted to loopback addresses")
	}
}

// NewClient requires HTTPS for remote panel URLs. Plain HTTP is permitted only
// for loopback addresses (localhost, 127.0.0.1, or ::1); localhost is pinned
// to a resolved loopback IP and HTTP proxy use is disabled. A custom HTTP
// client may be supplied for tests or enterprise trust stores; redirects are
// always disabled so credentials cannot be forwarded to another origin.
func NewClient(baseURL, token string, httpClient *http.Client) (*Client, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("3x-ui API token is required")
	}
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return nil, errors.New("3x-ui base URL is invalid")
	}
	if parsed == nil || parsed.Hostname() == "" ||
		(parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopbackHTTPHost(parsed.Hostname()))) ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("3x-ui base URL must use HTTPS except for loopback HTTP, without credentials, query, or fragment")
	}
	if parsed.Opaque != "" {
		return nil, errors.New("3x-ui base URL must be hierarchical")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	loopbackHTTP := parsed.Scheme == "http"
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
	if loopbackHTTP {
		var transport *http.Transport
		if httpClient.Transport == nil {
			transport = http.DefaultTransport.(*http.Transport).Clone()
		} else {
			transport = httpClient.Transport.(*http.Transport).Clone()
		}
		transport.Proxy = nil
		transport.DialContext = loopbackHTTPDialContext(parsed.Hostname())
		httpClient.Transport = transport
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
	objectBytes := envelope.Object
	if len(objectBytes) == 0 || string(objectBytes) == "null" {
		return Template{}, errors.New("3x-ui response does not contain obj.xraySetting")
	}
	// The pinned controller calls jsonObj(c, string(result), nil), so the
	// outer obj is a JSON string containing the xray response object. Some
	// documented/older clients expose obj directly as an object; accept both.
	var wrappedObject string
	if err := json.Unmarshal(objectBytes, &wrappedObject); err == nil {
		objectBytes = []byte(wrappedObject)
	}
	var object xraySettingsObject
	if json.Unmarshal(objectBytes, &object) != nil {
		return Template{}, errors.New("3x-ui response does not contain obj.xraySetting")
	}
	var raw []byte
	if len(object.XraySetting) == 0 || string(object.XraySetting) == "null" {
		return Template{}, errors.New("3x-ui response does not contain obj.xraySetting")
	}
	// The panel controller embeds the stored JSON as json.RawMessage (object).
	// Accept the documented/older JSON-string wire shape as well.
	var encodedString string
	if err := json.Unmarshal(object.XraySetting, &encodedString); err == nil {
		raw = []byte(encodedString)
	} else {
		raw = append([]byte(nil), object.XraySetting...)
	}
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
	tags := make([]string, 0, len(shape.Outbounds))
	for _, outbound := range shape.Outbounds {
		// Preserve malformed/duplicate tags for read-only diagnostics. The
		// preview builder independently rejects them before any write.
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



// UpdateXrayTemplate writes the complete template using the documented 3x-ui
// form endpoint. Callers must implement backup, read-after-write verification,
// runtime checks, and rollback around this low-level operation.
func (c *Client) UpdateXrayTemplate(ctx context.Context, config []byte, outboundTestURL string) error {
	if len(config) == 0 || len(config) > 4<<20 || !json.Valid(config) {
		return errors.New("Xray template must be valid JSON and no larger than 4 MiB")
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(config, &object); err != nil || object == nil {
		return errors.New("Xray template must be a JSON object")
	}
	form := url.Values{}
	form.Set("xraySetting", string(config))
	if strings.TrimSpace(outboundTestURL) != "" { form.Set("outboundTestUrl", outboundTestURL) }
	endpoint := *c.baseURL
	endpoint.Path = path.Join(endpoint.Path, "panel", "api", "xray", "update")
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), strings.NewReader(form.Encode()))
	if err != nil { return errors.New("create 3x-ui update request failed") }
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Authorization", "Bearer "+c.token)
	response, err := c.http.Do(request)
	if err != nil { return fmt.Errorf("3x-ui update request outcome is uncertain: %w", err) }
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK { return fmt.Errorf("3x-ui update returned HTTP status %d; outcome may be uncertain", response.StatusCode) }
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil || len(body) > maxResponseBytes { return errors.New("3x-ui update returned an unreadable or oversized response; outcome is uncertain") }
	var envelope apiEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil { return errors.New("3x-ui update returned an invalid response; outcome is uncertain") }
	if !envelope.Success { return errors.New("3x-ui rejected the Xray update; stored state must be checked") }
	return nil
}

// RuntimeStatus returns only the Xray process state from the panel status API.
// It deliberately discards all other status fields and diagnostic text.
func (c *Client) RuntimeStatus(ctx context.Context) (string, error) {
	endpoint := *c.baseURL
	endpoint.Path = path.Join(endpoint.Path, "panel", "api", "server", "status")
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil { return "", errors.New("create 3x-ui status request failed") }
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.token)
	response, err := c.http.Do(request)
	if err != nil { return "", errors.New("request 3x-ui runtime status failed") }
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK { return "", fmt.Errorf("3x-ui status returned HTTP status %d", response.StatusCode) }
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil || len(body) > maxResponseBytes { return "", errors.New("3x-ui status response is unreadable or oversized") }
	var envelope struct {
		Success bool `json:"success"`
		Object struct {
			Xray struct { State string `json:"state"` } `json:"xray"`
		} `json:"obj"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || !envelope.Success { return "", errors.New("3x-ui returned an invalid runtime status") }
	state := strings.ToLower(strings.TrimSpace(envelope.Object.Xray.State))
	if state != "running" && state != "stop" && state != "error" { return "", errors.New("3x-ui runtime status contains an unknown Xray state") }
	return state, nil
}
