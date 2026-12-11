package threexui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestValidateGeoDataConfigChecksPanelFilesAndBothTokenKinds(t *testing.T) {
	site := "geosite_routeweaver_1111111111111111.dat"
	ip := "geoip_routeweaver_2222222222222222.dat"
	requests := map[string]bool{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("missing bearer token")
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/secret/panel/api/xray/geodata/files":
			requests["files"] = true
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "obj": []map[string]string{{"name": site}, {"name": ip}}})
		case r.Method == http.MethodPost && r.URL.Path == "/secret/panel/api/xray/geodata/validate":
			if err := r.ParseForm(); err != nil { t.Error(err) }
			kind := r.Form.Get("kind")
			tokens := r.Form.Get("tokens")
			requests[kind] = true
			if kind == "domain" && !strings.Contains(tokens, "ext:"+site+":ROUTEWEAVER_FORCE_VPN") {
				t.Errorf("unexpected domain tokens: %q", tokens)
			}
			if kind == "ip" && !strings.Contains(tokens, "ext:"+ip+":ROUTEWEAVER_PRIVATE") {
				t.Errorf("unexpected IP tokens: %q", tokens)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "obj": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := NewClient(server.URL+"/secret", "test-token", server.Client())
	if err != nil { t.Fatal(err) }
	config := []byte(`{"outbounds":[{"tag":"direct"}],"routing":{"rules":[{"domain":["ext:`+site+`:ROUTEWEAVER_FORCE_VPN"],"ip":["ext:`+ip+`:ROUTEWEAVER_PRIVATE"]}]}}`)
	if err := client.ValidateGeoDataConfig(context.Background(), config); err != nil { t.Fatal(err) }
	for _, key := range []string{"files", "domain", "ip"} {
		if !requests[key] { t.Errorf("expected %s request", key) }
	}
}

func TestValidateGeoDataConfigRejectsMissingPanelFileBeforeTokenValidation(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "obj": []any{}})
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "test-token", server.Client())
	if err != nil { t.Fatal(err) }
	config := []byte(`{"routing":{"rules":[{"domain":["ext:geosite_routeweaver_1111111111111111.dat:ROUTEWEAVER_FORCE_VPN"]}]}}`)
	if err := client.ValidateGeoDataConfig(context.Background(), config); err == nil || !strings.Contains(err.Error(), "does not see required GeoData file") {
		t.Fatalf("expected missing panel file rejection, got %v", err)
	}
}

func TestValidateGeoDataConfigRejectsUnresolvedToken(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "obj": []map[string]string{{"name": "geosite_routeweaver_1111111111111111.dat"}}})
			return
		}
		_ = r.ParseForm()
		if r.Form.Get("kind") != "domain" { t.Errorf("kind = %q", r.Form.Get("kind")) }
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "obj": []map[string]string{{"token": "ext:geosite_routeweaver_1111111111111111.dat:ROUTEWEAVER_FORCE_VPN", "reason": "categoryMissing"}}})
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "test-token", server.Client())
	if err != nil { t.Fatal(err) }
	config := []byte(`{"routing":{"rules":[{"domain":["ext:geosite_routeweaver_1111111111111111.dat:ROUTEWEAVER_FORCE_VPN"]}]}}`)
	if err := client.ValidateGeoDataConfig(context.Background(), config); err == nil || !strings.Contains(err.Error(), "categoryMissing") {
		t.Fatalf("expected unresolved token rejection, got %v", err)
	}
}

func TestGeoDataRequestRejectsUnsuccessfulEnvelope(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "msg": "do not leak"})
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "test-token", server.Client())
	if err != nil { t.Fatal(err) }
	if _, err := client.ListGeoDataFiles(context.Background()); err == nil || strings.Contains(err.Error(), "do not leak") {
		t.Fatalf("expected generic panel rejection, got %v", err)
	}
}

var _ = url.Values{}
