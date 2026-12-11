package threexui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func applyPanel(t *testing.T, initial string, status string, update func(string, func(string)) bool) (*httptest.Server, *Client, *string, *string) {
	t.Helper()
	current := initial
	runtime := status
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer apply-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized); return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/panel/api/xray/":
			_ = json.NewEncoder(w).Encode(map[string]any{"success":true,"obj":map[string]any{"xraySetting":json.RawMessage(current),"outboundTestUrl":"https://check.example/"}})
		case r.Method == http.MethodGet && r.URL.Path == "/panel/api/server/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"success":true,"obj":map[string]any{"xray":map[string]any{"state":runtime}}})
		case r.Method == http.MethodPost && r.URL.Path == "/panel/api/xray/routeTest":
			if err := r.ParseForm(); err != nil { http.Error(w,"bad form",400); return }
			var config struct {
				Routing struct {
					Rules []struct {
						OutboundTag string `json:"outboundTag"`
						Domain []string `json:"domain"`
					} `json:"rules"`
				} `json:"routing"`
			}
			_ = json.Unmarshal([]byte(current), &config)
			matched, outbound := false, ""
			target := "domain:" + r.Form.Get("domain")
			for _, rule := range config.Routing.Rules {
				for _, domain := range rule.Domain {
					if domain == target {
						matched, outbound = true, rule.OutboundTag
					}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success":true,"obj":map[string]any{"matched":matched,"outboundTag":outbound}})
		case r.Method == http.MethodPost && r.URL.Path == "/panel/api/xray/update":
			if err := r.ParseForm(); err != nil { http.Error(w,"bad form",400); return }
			next := r.Form.Get("xraySetting")
			if update != nil {
				if update(next, func(state string) { runtime = state }) {
					current = next
					http.Error(w,"response lost after save",http.StatusBadGateway)
					return
				}
			} else {
				runtime = "running"
			}
			current = next
			_ = json.NewEncoder(w).Encode(map[string]any{"success":true})
		default:
			http.NotFound(w,r)
		}
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, "apply-token", server.Client())
	if err != nil { t.Fatal(err) }
	return server, client, &current, &runtime
}

func TestApplyCreatesPrivateBackupAndVerifiesReadback(t *testing.T) {
	original := `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`
	desired := `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"vpn","domain":["domain:example.com"]}]}}`
	_, client, current, _ := applyPanel(t, original, "running", nil)
	backupPath := newBackupTestPath(t)
	result, err := Apply(context.Background(), client, Template{RawConfig:[]byte(desired)}, backupPath)
	if err != nil { t.Fatal(err) }
	if *current != desired { t.Fatal("panel did not retain desired config") }
	info, err := os.Stat(backupPath)
	if err != nil { t.Fatal(err) }
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 { t.Fatalf("backup permissions = %o, want 600", info.Mode().Perm()) }
	data, err := os.ReadFile(backupPath)
	if err != nil { t.Fatal(err) }
	var backup Backup
	if err := json.Unmarshal(data, &backup); err != nil { t.Fatal(err) }
	if !sameJSON(backup.Config, []byte(original)) || backup.OutboundTestURL != "https://check.example/" || backup.ConfigSHA256 == "" {
		t.Fatalf("backup does not preserve original template: %+v", backup)
	}
	if result.RuntimeState != "running" || result.BackupSHA256 != backup.ConfigSHA256 { t.Fatalf("unexpected result: %+v", result) }
}

func TestApplyRefusesToOverwriteExistingBackup(t *testing.T) {
	original := `{"outbounds":[{"tag":"direct"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`
	desired := `{"outbounds":[{"tag":"direct"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"direct","domain":["domain:example.com"]}]}}`
	_, client, _, _ := applyPanel(t, original, "running", nil)
	backupPath := newBackupTestPath(t)
	if err := os.WriteFile(backupPath, []byte("keep"), 0o600); err != nil { t.Fatal(err) }
	_, err := Apply(context.Background(), client, Template{RawConfig:[]byte(desired)}, backupPath)
	if err == nil || !strings.Contains(err.Error(), "without overwriting") { t.Fatalf("expected no-overwrite refusal, got %v", err) }
	data, _ := os.ReadFile(backupPath)
	if string(data) != "keep" { t.Fatal("existing backup was overwritten") }
}

func TestApplyRollsBackWhenRuntimeHealthFails(t *testing.T) {
	original := `{"outbounds":[{"tag":"direct"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`
	desired := `{"outbounds":[{"tag":"direct"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"direct","domain":["domain:new-route.example"]}]}}`
	_, client, current, _ := applyPanel(t, original, "running", func(next string, setRuntime func(string)) bool {
		if strings.Contains(next, "new-route") { setRuntime("error") } else { setRuntime("running") }
		return false
	})
	backupPath := newBackupTestPath(t)
	_, err := Apply(context.Background(), client, Template{RawConfig:[]byte(desired)}, backupPath)
	if err == nil || !strings.Contains(err.Error(), "original template and runtime state verified") {
		t.Fatalf("expected verified rollback after failed health check, got %v", err)
	}
	if *current != original { t.Fatal("rollback did not restore original panel template") }
	if _, err := os.Stat(backupPath); err != nil { t.Fatalf("backup missing after rollback: %v", err) }
}


func TestApplyRollsBackWhenUpdateResponseIsUncertain(t *testing.T) {
	original := `{"outbounds":[{"tag":"direct"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`
	desired := `{"outbounds":[{"tag":"direct"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"direct","domain":["domain:uncertain.example"]}]}}`
	_, client, current, _ := applyPanel(t, original, "running", func(next string, setRuntime func(string)) bool {
		setRuntime("running")
		return strings.Contains(next, "uncertain.example")
	})
	backupPath := newBackupTestPath(t)
	_, err := Apply(context.Background(), client, Template{RawConfig:[]byte(desired)}, backupPath)
	if err == nil || !strings.Contains(err.Error(), "original template and runtime state verified") {
		t.Fatalf("expected rollback after uncertain API response, got %v", err)
	}
	if *current != original { t.Fatal("uncertain update was not rolled back") }
}


func TestApplyRestoresRuntimeWhenUpdateFailsBeforeSavingTemplate(t *testing.T) {
	original := `{"outbounds":[{"tag":"direct"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`
	desired := `{"outbounds":[{"tag":"direct"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"direct","domain":["domain:failed-before-save.example"]}]}}`
	current := original
	runtimeState := "running"
	updateCalls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer apply-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/panel/api/xray/":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "obj": map[string]any{"xraySetting": json.RawMessage(current), "outboundTestUrl": "https://check.example/"}})
		case r.Method == http.MethodGet && r.URL.Path == "/panel/api/server/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "obj": map[string]any{"xray": map[string]any{"state": runtimeState}}})
		case r.Method == http.MethodPost && r.URL.Path == "/panel/api/xray/update":
			if err := r.ParseForm(); err != nil { http.Error(w, "bad form", http.StatusBadRequest); return }
			updateCalls++
			if updateCalls == 1 {
				// The panel rejects the write before changing the template, but
				// leaves Xray unhealthy. Apply must restore/verify runtime state.
				runtimeState = "error"
				http.Error(w, "panel restart failed", http.StatusBadGateway)
				return
			}
			current = r.Form.Get("xraySetting")
			runtimeState = "running"
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, "apply-token", server.Client())
	if err != nil { t.Fatal(err) }
	backupPath := newBackupTestPath(t)
	_, err = Apply(context.Background(), client, Template{RawConfig: []byte(desired)}, backupPath)
	if err == nil || !strings.Contains(err.Error(), "original template and runtime state verified") {
		t.Fatalf("expected runtime recovery after a failed pre-save API update, got %v", err)
	}
	if current != original { t.Fatal("original template was not preserved") }
	if runtimeState != "running" { t.Fatalf("runtime state = %q, want running", runtimeState) }
	if updateCalls != 2 { t.Fatalf("update calls = %d, want initial failed write plus verified restore", updateCalls) }
	if _, err := os.Stat(backupPath); err != nil { t.Fatalf("backup missing after recovery: %v", err) }
}

func TestApplyWithRouteAssertionsVerifiesActiveRouter(t *testing.T) {
	original := `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`
	desired := `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"vpn","domain":["domain:vpn.example"]}]}}`
	_, client, current, _ := applyPanel(t, original, "running", nil)
	backupPath := newBackupTestPath(t)
	assertions := []RouteAssertion{{Domain:"vpn.example",Port:443,Network:"tcp",ExpectedOutboundTag:"vpn"}}
	result, err := ApplyWithRouteAssertions(context.Background(), client, Template{RawConfig:[]byte(desired)}, backupPath, assertions)
	if err != nil { t.Fatal(err) }
	if *current != desired { t.Fatal("panel did not retain asserted template") }
	if result.RuntimeState != "running" { t.Fatalf("unexpected runtime state: %+v",result) }
}

func TestApplyRollsBackWhenLiveRouteAssertionFails(t *testing.T) {
	original := `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`
	desired := `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"vpn","domain":["domain:wrong.example"]}]}}`
	_, client, current, _ := applyPanel(t, original, "running", nil)
	backupPath := newBackupTestPath(t)
	assertions := []RouteAssertion{{Domain:"wrong.example",Port:443,Network:"tcp",ExpectedOutboundTag:"direct"}}
	_, err := ApplyWithRouteAssertions(context.Background(), client, Template{RawConfig:[]byte(desired)}, backupPath, assertions)
	if err == nil || !strings.Contains(err.Error(),"active Xray route assertion failed") || !strings.Contains(err.Error(),"route baseline verified") {
		t.Fatalf("expected verified rollback after route assertion failure, got %v",err)
	}
	if *current != original { t.Fatal("route assertion failure did not restore original template") }
	if _, err := os.Stat(backupPath); err != nil { t.Fatalf("backup missing after route assertion rollback: %v",err) }
}

func TestApplyRejectsInvalidRouteAssertionsBeforeBackup(t *testing.T) {
	original := `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`
	desired := `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"vpn","domain":["domain:vpn.example"]}]}}`
	_, client, current, _ := applyPanel(t, original, "running", nil)
	backupPath := newBackupTestPath(t)
	assertions := []RouteAssertion{{Domain:"vpn.example",ExpectedOutboundTag:"missing"}}
	_, err := ApplyWithRouteAssertions(context.Background(), client, Template{RawConfig:[]byte(desired)}, backupPath, assertions)
	if err == nil || !strings.Contains(err.Error(),"missing outbound tag") { t.Fatalf("expected preflight refusal, got %v",err) }
	if *current != original { t.Fatal("invalid route assertion caused panel write") }
	if _, err := os.Stat(backupPath); !os.IsNotExist(err) { t.Fatalf("backup should not exist before preflight, stat err=%v",err) }
}


func TestApplyWithRouteAssertionsRequiresRunningXrayBeforeBackup(t *testing.T) {
	original := `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`
	desired := `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"vpn","domain":["domain:vpn.example"]}]}}`
	_, client, current, _ := applyPanel(t, original, "stop", nil)
	backupPath := newBackupTestPath(t)
	assertions := []RouteAssertion{{Domain:"vpn.example",ExpectedOutboundTag:"vpn"}}
	_, err := ApplyWithRouteAssertions(context.Background(), client, Template{RawConfig:[]byte(desired)}, backupPath, assertions)
	if err == nil || !strings.Contains(err.Error(),"require Xray to be running") { t.Fatalf("expected running-state preflight refusal, got %v",err) }
	if *current != original { t.Fatal("stopped Xray caused panel write") }
	if _, err := os.Stat(backupPath); !os.IsNotExist(err) { t.Fatalf("backup should not exist before running-state preflight, stat err=%v",err) }
}


func TestWriteBackupRejectsSymlinkedAncestor(t *testing.T) {
	root := t.TempDir()
	realRoot := filepath.Join(root, "real")
	if err := os.MkdirAll(filepath.Join(realRoot, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(realRoot, alias); err != nil {
		t.Skipf("symlink creation is unavailable: %v", err)
	}
	backupPath := filepath.Join(alias, "nested", "backup.json")
	if _, err := writeBackup(backupPath, Backup{}); err == nil || !strings.Contains(err.Error(), "real directory") {
		t.Fatalf("expected symlinked ancestor rejection, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(realRoot, "nested", "backup.json")); !os.IsNotExist(err) {
		t.Fatalf("backup was created through symlinked ancestor, stat err=%v", err)
	}
}


func TestApplyRefusesConcurrentPanelEditAfterBackup(t *testing.T) {
	original := `{"outbounds":[{"tag":"direct"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`
	concurrent := `{"outbounds":[{"tag":"direct"},{"tag":"other"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`
	desired := `{"outbounds":[{"tag":"direct"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"outboundTag":"direct","domain":["domain:example.com"]}]}}`

	current := original
	templateReads := 0
	updateCalls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer apply-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/panel/api/xray/":
			templateReads++
			if templateReads == 2 {
				// Simulate an administrator saving a new template after the
				// backup was written but before Apply's pre-write recheck.
				current = concurrent
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"obj": map[string]any{
					"xraySetting": json.RawMessage(current),
					"outboundTestUrl": "https://check.example/",
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/panel/api/server/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"obj": map[string]any{"xray": map[string]any{"state": "running"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/panel/api/xray/update":
			updateCalls++
			http.Error(w, "unexpected panel write", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	client, err := NewClient(server.URL, "apply-token", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	backupPath := newBackupTestPath(t)
	_, err = Apply(context.Background(), client, Template{RawConfig: []byte(desired)}, backupPath)
	if err == nil || !strings.Contains(err.Error(), "configuration changed concurrently") {
		t.Fatalf("expected concurrent-edit refusal, got %v", err)
	}
	if current != concurrent {
		t.Fatal("concurrent administrator configuration was overwritten")
	}
	if updateCalls != 0 {
		t.Fatalf("panel update calls = %d, want 0", updateCalls)
	}
	if templateReads != 2 {
		t.Fatalf("template reads = %d, want initial read and pre-write recheck", templateReads)
	}
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("pre-write backup should be retained for audit: %v", err)
	}
}
