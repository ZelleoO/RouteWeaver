package threexui

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newPanelServer(t *testing.T, status int, envelope any, check func(*http.Request)) (*httptest.Server, *http.Client) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if check != nil {
			check(r)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if envelope != nil {
			_ = json.NewEncoder(w).Encode(envelope)
		}
	}))
	t.Cleanup(server.Close)
	return server, server.Client()
}

func TestGetXrayTemplateReadsPanelTemplateWithoutChangingIt(t *testing.T) {
	config := `{"log":{"loglevel":"warning"},"inbounds":[{"tag":"in-443"}],"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","outboundTag":"direct"}]},"dns":{"servers":["1.1.1.1"]}}`
	envelope := map[string]any{
		"success": true,
		"obj": map[string]any{
			"xraySetting": config,
			"outboundTestUrl": "https://example.com/check",
		},
	}
	server, client := newPanelServer(t, http.StatusOK, envelope, func(r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/secret/panel/api/xray/" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("authorization header = %q, want Bearer token", got)
		}
	})
	panel, err := NewClient(server.URL+"/secret", "test-token", client)
	if err != nil {
		t.Fatal(err)
	}
	template, err := panel.GetXrayTemplate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if template.InboundCount != 1 || template.RoutingRuleCount != 1 {
		t.Fatalf("unexpected template counts: %+v", template)
	}
	if len(template.OutboundTags) != 2 || template.OutboundTags[0] != "direct" || template.OutboundTags[1] != "vpn" {
		t.Fatalf("unexpected outbound tags: %#v", template.OutboundTags)
	}
	if template.OutboundTestURL != "https://example.com/check" {
		t.Fatalf("outbound test URL = %q", template.OutboundTestURL)
	}
	if string(template.RawConfig) != config {
		t.Fatal("adapter changed the Xray template during read")
	}
}

func TestNewClientAllowsLoopbackHTTPAndRequiresToken(t *testing.T) {
	for _, baseURL := range []string{
		"http://127.0.0.1:13852/panel-path",
		"http://[::1]:13852/panel-path",
		"http://localhost:13852/panel-path",
	} {
		t.Run(baseURL, func(t *testing.T) {
			if _, err := NewClient(baseURL, "secret", nil); err != nil {
				t.Fatalf("loopback HTTP URL was rejected: %v", err)
			}
		})
	}
	if _, err := NewClient("http://127.0.0.1:13852/panel-path", "", nil); err == nil {
		t.Fatal("missing API token was accepted")
	}
}

func TestNewClientRejectsHTTPOutsideLoopback(t *testing.T) {
	for _, baseURL := range []string{
		"http://panel.example",
		"http://192.168.1.10:13852",
		"http://10.0.0.1:13852",
		"http://8.8.8.8:13852",
		"http://0.0.0.0:13852",
		"http://127.0.0.1.example:13852",
	} {
		t.Run(baseURL, func(t *testing.T) {
			if _, err := NewClient(baseURL, "secret", nil); err == nil {
				t.Fatal("non-loopback HTTP URL was accepted")
			}
		})
	}
}

func TestNewClientLoopbackHTTPReadsPanelThroughLocalhost(t *testing.T) {
	config := `{"outbounds":[{"tag":"direct"}],"routing":{"rules":[]}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/secret/panel/api/xray/" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("authorization header = %q, want Bearer token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"obj": map[string]any{"xraySetting": config},
		})
	}))
	t.Cleanup(server.Close)
	localURL := strings.Replace(server.URL, "127.0.0.1", "localhost", 1) + "/secret"
	panel, err := NewClient(localURL, "test-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := panel.GetXrayTemplate(context.Background()); err != nil {
		t.Fatalf("loopback HTTP request failed: %v", err)
	}
}

func TestNewClientRejectsDisabledTLSVerification(t *testing.T) {
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	httpClient := &http.Client{Transport: transport}
	if _, err := NewClient("https://panel.example", "token", httpClient); err == nil {
		t.Fatal("client accepted disabled TLS certificate verification")
	}
}

func TestGetXrayTemplateRejectsUnsuccessfulEnvelope(t *testing.T) {
	server, httpClient := newPanelServer(t, http.StatusOK, map[string]any{
		"success": false, "msg": "unauthorized",
	}, nil)
	panel, err := NewClient(server.URL, "bad-token", httpClient)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := panel.GetXrayTemplate(context.Background()); err == nil || !strings.Contains(err.Error(), "rejected") || strings.Contains(err.Error(), "unauthorized") {
		t.Fatalf("expected generic API rejection without echoing panel text, got %v", err)
	}
}

func TestGetXrayTemplateRejectsInvalidConfig(t *testing.T) {
	for _, test := range []struct {
		name, config string
	}{
		{name: "invalid JSON", config: "{broken"},
		{name: "array instead of object", config: "[]"},
		{name: "missing outbounds", config: `{"inbounds":[]}`},
		{name: "invalid routing", config: `{"outbounds":[{"tag":"direct"}],"routing":[]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			server, httpClient := newPanelServer(t, http.StatusOK, map[string]any{
				"success": true,
				"obj": map[string]any{"xraySetting": test.config},
			}, nil)
			panel, err := NewClient(server.URL, "test-token", httpClient)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := panel.GetXrayTemplate(context.Background()); err == nil {
				t.Fatal("invalid panel config was accepted")
			}
		})
	}
}

func TestGetXrayTemplatePreservesInvalidOutboundTagsForDiagnostics(t *testing.T) {
	config := `{"outbounds":[{"tag":""},{"tag":"direct"},{"tag":"direct"}]}`
	server, httpClient := newPanelServer(t, http.StatusOK, map[string]any{
		"success": true, "obj": map[string]any{"xraySetting": config},
	}, nil)
	panel, err := NewClient(server.URL, "test-token", httpClient)
	if err != nil { t.Fatal(err) }
	template, err := panel.GetXrayTemplate(context.Background())
	if err != nil { t.Fatalf("read-only diagnostics should receive structurally valid template: %v", err) }
	findings, err := DiagnoseTemplate(template)
	if err != nil { t.Fatal(err) }
	codes := map[string]bool{}
	for _, finding := range findings { codes[finding.Code] = true }
	if !codes["OUTBOUND_TAG_MISSING"] || !codes["OUTBOUND_TAG_DUPLICATE"] {
		t.Fatalf("missing outbound diagnostics: %#v", findings)
	}
	if _, err := BuildRoutingPreview(template, []byte(`{"routing":{"rules":[{"outboundTag":"direct"}]}}`)); err == nil {
		t.Fatal("preview accepted invalid outbound tags")
	}
}

func TestGetXrayTemplateDoesNotFollowRedirect(t *testing.T) {
	requests := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Redirect(w, r, "/redirected", http.StatusFound)
	}))
	t.Cleanup(server.Close)
	panel, err := NewClient(server.URL, "test-token", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := panel.GetXrayTemplate(context.Background()); err == nil {
		t.Fatal("redirect response should not be followed or accepted")
	}
	if requests != 1 {
		t.Fatalf("got %d requests, want exactly one", requests)
	}
}

func TestGetXrayTemplateRejectsOversizedResponse(t *testing.T) {
	large := strings.Repeat("x", maxResponseBytes+1)
	server, httpClient := newPanelServer(t, http.StatusOK, map[string]any{
		"success": true,
		"obj": map[string]any{"xraySetting": large},
	}, nil)
	panel, err := NewClient(server.URL, "test-token", httpClient)
	if err != nil {
		t.Fatal(err)
	}
	_, err = panel.GetXrayTemplate(context.Background())
	if err == nil || !strings.Contains(err.Error(), "4 MiB") {
		t.Fatalf("expected response size rejection, got %v", err)
	}
}

func TestGetXrayTemplateRejectsNonOKStatus(t *testing.T) {
	server, httpClient := newPanelServer(t, http.StatusUnauthorized, map[string]any{
		"success": false, "msg": "unauthorized",
	}, nil)
	panel, err := NewClient(server.URL, "test-token", httpClient)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := panel.GetXrayTemplate(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected HTTP status error, got %v", err)
	}
}

func ExampleNewClient() {
	_, err := NewClient("https://panel.example", "token-from-env", nil)
	fmt.Println(err == nil)
	// Output: true
}


func TestUpdateXrayTemplateUsesDocumentedFormEndpoint(t *testing.T) {
	config := `{"outbounds":[{"tag":"direct"}]}`
	server, httpClient := newPanelServer(t, http.StatusOK, map[string]any{"success":true}, func(r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/secret/panel/api/xray/update" { t.Errorf("unexpected update request %s %s", r.Method, r.URL.Path) }
		if r.Header.Get("Authorization") != "Bearer test-token" { t.Error("missing bearer token") }
		if err := r.ParseForm(); err != nil { t.Errorf("parse form: %v", err) }
		if r.Form.Get("xraySetting") != config || r.Form.Get("outboundTestUrl") != "https://probe.example/" { t.Error("update form did not preserve full config and outbound test URL") }
	})
	panel, err := NewClient(server.URL+"/secret", "test-token", httpClient)
	if err != nil { t.Fatal(err) }
	if err := panel.UpdateXrayTemplate(context.Background(), []byte(config), "https://probe.example/"); err != nil { t.Fatal(err) }
}

func TestUpdateXrayTemplateRejectsInvalidConfigBeforeNetwork(t *testing.T) {
	requests := 0
	server, httpClient := newPanelServer(t, http.StatusOK, map[string]any{"success":true}, func(*http.Request) { requests++ })
	panel, err := NewClient(server.URL, "test-token", httpClient)
	if err != nil { t.Fatal(err) }
	if err := panel.UpdateXrayTemplate(context.Background(), []byte("not-json"), ""); err == nil { t.Fatal("invalid JSON was accepted") }
	if requests != 0 { t.Fatalf("invalid config caused %d requests", requests) }
}

func TestRuntimeStatusReturnsOnlyValidatedState(t *testing.T) {
	server, httpClient := newPanelServer(t, http.StatusOK, map[string]any{"success":true,"obj":map[string]any{"xray":map[string]any{"state":"running","errorMsg":"secret-value"}}}, func(r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/secret/panel/api/server/status" { t.Errorf("unexpected status request %s %s", r.Method, r.URL.Path) }
	})
	panel, err := NewClient(server.URL+"/secret", "test-token", httpClient)
	if err != nil { t.Fatal(err) }
	state, err := panel.RuntimeStatus(context.Background())
	if err != nil || state != "running" { t.Fatalf("state=%q err=%v", state, err) }
}


func TestGetXrayTemplateAcceptsControllerRawObjectResponse(t *testing.T) {
	config := `{"outbounds":[{"tag":"direct"}],"routing":{"rules":[]}}`
	server, httpClient := newPanelServer(t, http.StatusOK, map[string]any{
		"success": true,
		"obj": map[string]any{
			"xraySetting": json.RawMessage(config),
			"outboundTestUrl": "https://probe.example/",
		},
	}, nil)
	panel, err := NewClient(server.URL, "test-token", httpClient)
	if err != nil { t.Fatal(err) }
	template, err := panel.GetXrayTemplate(context.Background())
	if err != nil { t.Fatal(err) }
	if !sameJSON(template.RawConfig, []byte(config)) { t.Fatal("raw object template was not preserved") }
}
func TestGetXrayTemplateAcceptsActualControllerStringWrappedObject(t *testing.T) {
	config := `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[]}}`
	inner, err := json.Marshal(map[string]any{
		"xraySetting": json.RawMessage(config),
		"outboundTestUrl": "https://probe.example/",
	})
	if err != nil { t.Fatal(err) }
	server, httpClient := newPanelServer(t, http.StatusOK, map[string]any{
		"success": true,
		"obj": string(inner),
	}, nil)
	panel, err := NewClient(server.URL, "test-token", httpClient)
	if err != nil { t.Fatal(err) }
	template, err := panel.GetXrayTemplate(context.Background())
	if err != nil { t.Fatal(err) }
	if !sameJSON(template.RawConfig, []byte(config)) { t.Fatal("string-wrapped controller template was not decoded") }
	if template.OutboundTestURL != "https://probe.example/" { t.Fatalf("unexpected outbound test URL: %q", template.OutboundTestURL) }
}

