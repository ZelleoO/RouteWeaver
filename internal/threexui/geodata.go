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
	"sort"
	"strings"
)

type GeoDataFile struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type GeoDataIssue struct {
	Token  string `json:"token"`
	Reason string `json:"reason"`
	File   string `json:"file,omitempty"`
	Code   string `json:"code,omitempty"`
}

func (c *Client) geodataRequest(ctx context.Context, method, suffix string, form url.Values) (json.RawMessage, error) {
	endpoint := *c.baseURL
	endpoint.Path = path.Join(endpoint.Path, "panel", "api", "xray", "geodata", suffix)
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint.String(), body)
	if err != nil {
		return nil, errors.New("create 3x-ui GeoData request failed")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.token)
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request 3x-ui GeoData endpoint: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("3x-ui GeoData endpoint returned HTTP status %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil || len(data) > maxResponseBytes {
		return nil, errors.New("3x-ui GeoData response is unreadable or oversized")
	}
	var envelope apiEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil || !envelope.Success {
		return nil, errors.New("3x-ui rejected the GeoData request")
	}
	object := envelope.Object
	var wrapped string
	if err := json.Unmarshal(object, &wrapped); err == nil {
		object = json.RawMessage(wrapped)
	}
	if len(object) == 0 || string(object) == "null" {
		return nil, errors.New("3x-ui GeoData response has no object")
	}
	return object, nil
}

// ListGeoDataFiles returns the databases visible to the running 3x-ui panel.
func (c *Client) ListGeoDataFiles(ctx context.Context) ([]GeoDataFile, error) {
	object, err := c.geodataRequest(ctx, http.MethodGet, "files", nil)
	if err != nil {
		return nil, err
	}
	var files []GeoDataFile
	if err := json.Unmarshal(object, &files); err != nil || files == nil {
		return nil, errors.New("3x-ui returned an invalid GeoData file list")
	}
	return files, nil
}

func (c *Client) validateGeoDataTokens(ctx context.Context, kind string, tokens []string) error {
	if len(tokens) == 0 {
		return nil
	}
	if len(tokens) > 500 {
		return errors.New("3x-ui GeoData validation is limited to 500 tokens per kind")
	}
	form := url.Values{}
	form.Set("kind", kind)
	form.Set("tokens", strings.Join(tokens, ","))
	object, err := c.geodataRequest(ctx, http.MethodPost, "validate", form)
	if err != nil {
		return err
	}
	var issues []GeoDataIssue
	if err := json.Unmarshal(object, &issues); err != nil || issues == nil {
		return errors.New("3x-ui returned an invalid GeoData validation result")
	}
	if len(issues) > 0 {
		parts := make([]string, 0, len(issues))
		for _, issue := range issues {
			parts = append(parts, issue.Token+" ("+issue.Reason+")")
		}
		return fmt.Errorf("3x-ui cannot resolve GeoData tokens: %s", strings.Join(parts, ", "))
	}
	return nil
}

// ValidateGeoDataConfig checks that every external GeoSite/GeoIP selector in
// the proposed full Xray config is visible and resolvable by the running panel.
// This is a precondition for changing the live template.
func (c *Client) ValidateGeoDataConfig(ctx context.Context, config []byte) error {
	var parsed struct {
		Routing struct {
			Rules []struct {
				Domain []string `json:"domain"`
				IP     []string `json:"ip"`
			} `json:"rules"`
		} `json:"routing"`
	}
	if err := json.Unmarshal(config, &parsed); err != nil {
		return errors.New("decode proposed Xray config for GeoData validation")
	}
	domainTokens, ipTokens := []string{}, []string{}
	requiredFiles := map[string]struct{}{}
	for _, rule := range parsed.Routing.Rules {
		for _, token := range rule.Domain {
			if strings.HasPrefix(token, "ext:") {
				domainTokens = append(domainTokens, token)
				file, _, ok := strings.Cut(strings.TrimPrefix(token, "ext:"), ":")
				if !ok || !strings.HasPrefix(file, "geosite_") {
					return fmt.Errorf("unexpected external GeoSite selector %q", token)
				}
				requiredFiles[file] = struct{}{}
			}
		}
		for _, token := range rule.IP {
			if strings.HasPrefix(token, "ext:") {
				ipTokens = append(ipTokens, token)
				file, _, ok := strings.Cut(strings.TrimPrefix(token, "ext:"), ":")
				if !ok || !strings.HasPrefix(file, "geoip_") {
					return fmt.Errorf("unexpected external GeoIP selector %q", token)
				}
				requiredFiles[file] = struct{}{}
			}
		}
	}
	if len(requiredFiles) == 0 {
		return nil
	}
	files, err := c.ListGeoDataFiles(ctx)
	if err != nil {
		return err
	}
	available := make(map[string]struct{}, len(files))
	for _, file := range files {
		available[file.Name] = struct{}{}
	}
	for name := range requiredFiles {
		if _, ok := available[name]; !ok {
			return fmt.Errorf("3x-ui does not see required GeoData file %s; check the panel's Xray asset directory", name)
		}
	}
	sort.Strings(domainTokens)
	sort.Strings(ipTokens)
	domainTokens = uniqueTokens(domainTokens)
	ipTokens = uniqueTokens(ipTokens)
	if err := c.validateGeoDataTokens(ctx, "domain", domainTokens); err != nil {
		return err
	}
	if err := c.validateGeoDataTokens(ctx, "ip", ipTokens); err != nil {
		return err
	}
	return nil
}

func uniqueTokens(tokens []string) []string {
	if len(tokens) < 2 {
		return tokens
	}
	out := tokens[:1]
	for _, token := range tokens[1:] {
		if token != out[len(out)-1] {
			out = append(out, token)
		}
	}
	return out
}
