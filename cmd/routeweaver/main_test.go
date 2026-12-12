package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
	"github.com/ZelleoO/RouteWeaver/internal/config"
	"github.com/ZelleoO/RouteWeaver/internal/sources"
	"github.com/ZelleoO/RouteWeaver/internal/releasefeed"
	"github.com/ZelleoO/RouteWeaver/internal/updater"
)

func TestPrintUpdateCheck(t *testing.T) {
	var output bytes.Buffer
	printUpdateCheck(&output, updater.Result{
		CurrentVersion: "1.0.0", LatestVersion: "1.1.0", UpdateAvailable: true,
		AssetName: "routeweaver-v1.1.0-linux-amd64.tar.gz", AssetSize: 123,
		AssetURL: "https://github.com/acme/RouteWeaver/releases/download/v1.1.0/routeweaver-v1.1.0-linux-amd64.tar.gz",
		ChecksumsURL: "https://github.com/acme/RouteWeaver/releases/download/v1.1.0/SHA256SUMS",
	})
	for _, want := range []string{"1.0.0 -> 1.1.0", "routeweaver-v1.1.0-linux-amd64.tar.gz", "does not authenticate"} {
		if !strings.Contains(output.String(), want) { t.Fatalf("update check output missing %q: %s", want, output.String()) }
	}
	output.Reset()
	printUpdateCheck(&output, updater.Result{CurrentVersion:"1.1.0",LatestVersion:"1.1.0"})
	if !strings.Contains(output.String(),"is up to date") { t.Fatalf("up-to-date output missing: %s",output.String()) }
}

func TestWritePrivatePreviewCreatesNewFileAndRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "preview.json")
	content := []byte("{\"outbounds\":[]}")
	written, err := writePrivatePreview(path, content)
	if err != nil {
		t.Fatal(err)
	}
	if written != path {
		t.Fatalf("written path = %q, want %q", written, path)
	}
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, content) {
		t.Fatalf("preview contents = %q, want %q", actual, content)
	}
	if _, err := writePrivatePreview(path, []byte("replacement")); err == nil {
		t.Fatal("existing preview file was overwritten")
	}
	actual, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, content) {
		t.Fatalf("existing preview changed after refused overwrite: %q", actual)
	}
}

func TestParseBuildArgs(t *testing.T) {
	sources, root, policy, err := parseBuildArgs(nil)
	if err != nil { t.Fatal(err) }
	if sources != "config/sources.example.yaml" || root != "." || policy != "config/policy.example.yaml" {
		t.Fatalf("unexpected defaults: %q %q %q", sources, root, policy)
	}
	sources, root, policy, err = parseBuildArgs([]string{"sources.yaml", "data", "policy.yaml"})
	if err != nil { t.Fatal(err) }
	if sources != "sources.yaml" || root != "data" || policy != "policy.yaml" {
		t.Fatalf("unexpected custom args: %q %q %q", sources, root, policy)
	}
	if _, _, _, err := parseBuildArgs([]string{"a", "b", "c", "d"}); err == nil {
		t.Fatal("expected too many arguments error")
	}
}

func TestRunBuildIncludesLocalManualOverrides(t *testing.T) {
	project := t.TempDir()
	dataRoot := filepath.Join(project, "data")
	if err := os.MkdirAll(filepath.Join(project, "config", "overrides"), 0o750); err != nil { t.Fatal(err) }
	overrideFiles := map[string]string{
		"blocked.txt": "",
		"force-vpn.txt": "",
		"force-direct.txt": "manual.example.org\n",
		"blocked-domains.txt": "",
		"blocked-ipv4.txt": "",
		"blocked-ipv6.txt": "",
	}
	for name, value := range overrideFiles {
		path := filepath.Join(project, "config", "overrides", name)
		if err := os.WriteFile(path, []byte(value), 0o640); err != nil { t.Fatal(err) }
	}
	sourcesPath := filepath.Join(project, "sources.yaml")
	sourcesYAML := `schema_version: "1.0"
settings:
  fetch_timeout: "30s"
  max_download_size_mb: 10
  verify_tls: true
  retain_raw_snapshots: true
sources:
  - id: "feed"
    name: "Licensed test feed"
    enabled: true
    url: "https://example.org/domains.txt"
    format: "domain-list"
    category: "blocked-domains"
    update_interval: "24h"
    on_error: "keep_previous"
    license:
      name: "CC0-1.0"
      url: "https://example.org/license"
      redistribution_allowed: true
      commercial_use_allowed: true
      share_alike: false
      evidence:
        type: "explicit-data-license"
        url: "https://example.org/data-license"
        scope: "feed-data"
        reviewed_at: "2026-12-09"
      attribution_required: false
`
	if err := os.WriteFile(sourcesPath, []byte(sourcesYAML), 0o640); err != nil { t.Fatal(err) }
	state := sources.SourceState{
		SchemaVersion: "1.0", SourceID: "feed", Category: "blocked-domains", Format: "domain-list",
		UpdatedAt: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC), RawSHA256: strings.Repeat("a", 64),
		Parsed: sources.ParsedList{
			Domains: []string{"feed-only.example.net"},
			Stats: sources.ParseStats{InputEntries: 1, UniqueEntries: 1},
		},
	}
	stateBytes, err := json.Marshal(state)
	if err != nil { t.Fatal(err) }
	statePath := filepath.Join(dataRoot, "state", "sources", "feed.json")
	if err := os.MkdirAll(filepath.Dir(statePath), 0o750); err != nil { t.Fatal(err) }
	if err := os.WriteFile(statePath, stateBytes, 0o640); err != nil { t.Fatal(err) }
	policyPath := filepath.Join(project, "policy.yaml")
	policyYAML := `schema_version: "1.0"
policy:
  name: "test"
  outbounds:
    direct: "direct-out"
    vpn: "vpn-out"
    block: "block-out"
  default_action: "direct"
  precedence:
    - category: "blocked"
      action: "block"
      protected: true
    - category: "private"
      action: "direct"
      protected: true
    - category: "force-vpn"
      action: "vpn"
    - category: "force-direct"
      action: "direct"
    - category: "blocked-domains"
      action: "vpn"
    - category: "blocked-ipv4"
      action: "vpn"
    - category: "blocked-ipv6"
      action: "vpn"
private_networks:
  ipv4: ["10.0.0.0/8"]
  ipv6: ["fc00::/7"]
`
	if err := os.WriteFile(policyPath, []byte(policyYAML), 0o640); err != nil { t.Fatal(err) }

	oldWD, err := os.Getwd()
	if err != nil { t.Fatal(err) }
	if err := os.Chdir(project); err != nil { t.Fatal(err) }
	defer func() { _ = os.Chdir(oldWD) }()

	if err := runBuild(sourcesPath, dataRoot, policyPath, false); err != nil {
		t.Fatalf("runBuild failed: %v", err)
	}
	if err := aggregate.VerifyLatest(dataRoot); err != nil {
		t.Fatalf("built routing-data bundle failed independent verification: %v", err)
	}
	latest := filepath.Join(dataRoot, "build", "latest.json")
	if _, err := os.Stat(latest); err != nil { t.Fatalf("latest pointer missing: %v", err) }
	entries, err := os.ReadDir(filepath.Join(dataRoot, "build", "releases"))
	if err != nil { t.Fatal(err) }
	if len(entries) != 1 { t.Fatalf("got %d releases, want 1", len(entries)) }
	routingPath := filepath.Join(dataRoot, "build", "releases", entries[0].Name(), "xray-routing.json")
	routingJSON, err := os.ReadFile(routingPath)
	if err != nil { t.Fatal(err) }
	manifestPath := filepath.Join(dataRoot, "build", "releases", entries[0].Name(), "manifest.json")
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil { t.Fatal(err) }
	var manifest struct {
		GeoSiteAlias string `json:"geosite_alias"`
		GeoIPAlias string `json:"geoip_alias"`
		Sources []struct {
			SourceID string `json:"source_id"`
			CommercialUseAllowed *bool `json:"commercial_use_allowed"`
			ShareAlike *bool `json:"share_alike"`
			LicenseEvidence *struct {
				Type string `json:"type"`
				URL string `json:"url"`
				Scope string `json:"scope"`
				ReviewedAt string `json:"reviewed_at"`
			} `json:"license_evidence"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil { t.Fatal(err) }
	expectedSite := "ext:geosite_" + manifest.GeoSiteAlias + ".dat:ROUTEWEAVER_FORCE_DIRECT"
	if manifest.GeoSiteAlias == "" || !contains(string(routingJSON), expectedSite) {
		t.Fatalf("manual override custom GeoSite selector missing from Xray routing: %s", routingJSON)
	}
	expectedIP := "ext:geoip_" + manifest.GeoIPAlias + ".dat:ROUTEWEAVER_PRIVATE"
	if manifest.GeoIPAlias == "" || !contains(string(routingJSON), expectedIP) {
		t.Fatalf("private custom GeoIP selector missing from Xray routing: %s", routingJSON)
	}
	geoIPPath := filepath.Join(dataRoot, "build", "releases", entries[0].Name(), "geoip.dat")
	geoIP, err := os.ReadFile(geoIPPath)
	if err != nil { t.Fatalf("GeoIP asset missing: %v", err) }
	if !bytes.Contains(geoIP, []byte("ROUTEWEAVER_PRIVATE")) { t.Fatal("GeoIP asset is missing ROUTEWEAVER_PRIVATE") }
	if !bytes.Contains(geoIP, []byte{10, 0, 0, 0}) { t.Fatal("GeoIP asset is missing configured 10.0.0.0/8 network") }
	if len(manifest.Sources) == 0 || manifest.Sources[0].SourceID != "feed" || manifest.Sources[0].LicenseEvidence == nil {
		t.Fatalf("source license evidence missing from generated manifest: %+v", manifest.Sources)
	}
	if manifest.Sources[0].CommercialUseAllowed == nil || !*manifest.Sources[0].CommercialUseAllowed ||
		manifest.Sources[0].ShareAlike == nil || *manifest.Sources[0].ShareAlike {
		t.Fatalf("source license reuse terms missing from generated manifest: %+v", manifest.Sources[0])
	}
	if manifest.Sources[0].LicenseEvidence.Scope != "feed-data" || manifest.Sources[0].LicenseEvidence.ReviewedAt != "2026-12-09" {
		t.Fatalf("source license evidence was not preserved: %+v", manifest.Sources[0].LicenseEvidence)
	}
	geoSitePath := filepath.Join(dataRoot, "build", "releases", entries[0].Name(), "geosite.dat")
	if info, err := os.Stat(geoSitePath); err != nil || info.Size() == 0 { t.Fatalf("GeoSite asset missing or empty: %v", err) }

}

func contains(value, part string) bool {
	for i := 0; i+len(part) <= len(value); i++ {
		if value[i:i+len(part)] == part { return true }
	}
	return false
}


func TestSourceNeedsUpdateRespectsInterval(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC()
	source := config.Source{ID: "feed", Category: "blocked-domains", Format: "domain-list", UpdateInterval: "1h"}

	due, err := sourceNeedsUpdate(root, source, now)
	if err != nil || !due {
		t.Fatalf("source without a previous state must be due, got due=%v err=%v", due, err)
	}

	writeTestSourceState(t, root, now.Add(-30*time.Minute), "blocked-domains", "domain-list")
	due, err = sourceNeedsUpdate(root, source, now)
	if err != nil || due {
		t.Fatalf("source updated 30m ago must not be due, got due=%v err=%v", due, err)
	}

	writeTestSourceState(t, root, now.Add(-2*time.Hour), "blocked-domains", "domain-list")
	due, err = sourceNeedsUpdate(root, source, now)
	if err != nil || !due {
		t.Fatalf("source updated 2h ago must be due, got due=%v err=%v", due, err)
	}
}

func TestSourceNeedsUpdateRefreshesChangedCategoryOrFormat(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC()
	writeTestSourceState(t, root, now.Add(-10*time.Minute), "blocked-domains", "domain-list")

	source := config.Source{ID: "feed", Category: "blocked-ipv4", Format: "ip-list", UpdateInterval: "24h"}
	due, err := sourceNeedsUpdate(root, source, now)
	if err != nil || !due {
		t.Fatalf("category/format change must force refresh, got due=%v err=%v", due, err)
	}
}

func TestSourceNeedsUpdateFailsOnCorruptState(t *testing.T) {
	root := t.TempDir()
	statePath := filepath.Join(root, "state", "sources", "feed.json")
	if err := os.MkdirAll(filepath.Dir(statePath), 0o750); err != nil { t.Fatal(err) }
	if err := os.WriteFile(statePath, []byte("{broken"), 0o640); err != nil { t.Fatal(err) }

	source := config.Source{ID: "feed", Category: "blocked-domains", Format: "domain-list", UpdateInterval: "1h"}
	if _, err := sourceNeedsUpdate(root, source, time.Now()); err == nil {
		t.Fatal("corrupt source state must fail closed")
	}
}

func writeTestSourceState(t *testing.T, root string, updatedAt time.Time, category, format string) {
	t.Helper()
	state := sources.SourceState{
		SchemaVersion: "1.0",
		SourceID: "feed",
		Category: category,
		Format: format,
		UpdatedAt: updatedAt,
		RawSHA256: strings.Repeat("a", 64),
		Parsed: sources.ParsedList{
			Domains: []string{"example.org"},
			Stats: sources.ParseStats{InputEntries: 1, UniqueEntries: 1},
		},
	}
	encoded, err := json.Marshal(state)
	if err != nil { t.Fatal(err) }
	path := filepath.Join(root, "state", "sources", "feed.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil { t.Fatal(err) }
	if err := os.WriteFile(path, encoded, 0o640); err != nil { t.Fatal(err) }
}


func TestParseDownloadArgs(t *testing.T) {
	repository, root, err := parseDownloadArgs(nil)
	if err != nil {
		t.Fatal(err)
	}
	if repository != "ZelleoO/RouteWeaver" || root != "." {
		t.Fatalf("unexpected defaults: %q %q", repository, root)
	}
	repository, root, err = parseDownloadArgs([]string{"example/project", "data"})
	if err != nil {
		t.Fatal(err)
	}
	if repository != "example/project" || root != "data" {
		t.Fatalf("unexpected custom arguments: %q %q", repository, root)
	}
	if _, _, err := parseDownloadArgs([]string{"invalid", "too", "many"}); err == nil {
		t.Fatal("expected too many arguments error")
	}
}

func TestPrintDownloadResultEndsWithNewline(t *testing.T) {
	var output bytes.Buffer
	printDownloadResult(&output, releasefeed.Result{
		Tag: "routing-data-42", Repository: "owner/repo", Files: 5, Bytes: 1234,
		BundleSHA256: strings.Repeat("a", 64),
	})
	got := output.String()
	if !strings.HasSuffix(got, "\n") {
		t.Fatalf("download result output must end with a newline: %q", got)
	}
	if strings.Contains(got, `\n`) {
		t.Fatalf("download result output contains a literal backslash-n: %q", got)
	}
}


func TestLoadRouteAssertions(t *testing.T) {
	dir:=t.TempDir()
	path:=filepath.Join(dir,"checks.json")
	valid:=`{"checks":[{"domain":"vpn.example.net","port":443,"network":"tcp","expectedOutboundTag":"vpn"},{"ip":"2001:db8::1","expectedOutboundTag":"direct"}]}`
	if err:=os.WriteFile(path,[]byte(valid),0o600);err!=nil{t.Fatal(err)}
	checks,err:=loadRouteAssertions(path)
	if err!=nil{t.Fatal(err)}
	if len(checks)!=2||checks[0].Domain!="vpn.example.net"||checks[1].IP!="2001:db8::1"{t.Fatalf("unexpected route checks: %+v",checks)}
}

func TestLoadRouteAssertionsRejectsInvalidFiles(t *testing.T) {
	dir:=t.TempDir()
	for _,tc:=range []struct{name,content string}{
		{name:"unknown field",content:`{"checks":[{"domain":"example.org","expectedOutboundTag":"direct","unexpected":true}]}`},
		{name:"empty checks",content:`{"checks":[]}`},
		{name:"trailing JSON",content:`{"checks":[{"domain":"example.org","expectedOutboundTag":"direct"}]} {}`},
		{name:"invalid JSON",content:"{broken"},
	}{
		t.Run(tc.name,func(t *testing.T){
			path:=filepath.Join(dir,"checks-"+strings.ReplaceAll(tc.name," ","-")+".json")
			if err:=os.WriteFile(path,[]byte(tc.content),0o600);err!=nil{t.Fatal(err)}
			if _,err:=loadRouteAssertions(path);err==nil{t.Fatal("invalid route checks file was accepted")}
		})
	}
}


func TestParsePolicyPath(t *testing.T) {
	got, err := parsePolicyPath(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "config/policy.example.yaml" {
		t.Fatalf("default policy path = %q", got)
	}
	got, err = parsePolicyPath([]string{"./config/policy.yaml"})
	if err != nil || got != "./config/policy.yaml" {
		t.Fatalf("custom policy path = %q, err = %v", got, err)
	}
	if _, err := parsePolicyPath([]string{"one.yaml", "two.yaml"}); err == nil {
		t.Fatal("expected multiple policy paths to be rejected")
	}
}

func TestParseExplainArgs(t *testing.T) {
	kind, value, policy, err := parseExplainArgs([]string{"domain", "example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if kind != "domain" || value != "example.org" || policy != "config/policy.example.yaml" {
		t.Fatalf("unexpected defaults: %q %q %q", kind, value, policy)
	}
	kind, value, policy, err = parseExplainArgs([]string{"ip", "2001:db8::1", "custom-policy.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	if kind != "ip" || value != "2001:db8::1" || policy != "custom-policy.yaml" {
		t.Fatalf("unexpected custom args: %q %q %q", kind, value, policy)
	}
	if _, _, _, err := parseExplainArgs([]string{"domain"}); err == nil {
		t.Fatal("expected incomplete explain arguments to be rejected")
	}
	if _, _, _, err := parseExplainArgs([]string{"domain", "example.org", "policy.yaml", "extra"}); err == nil {
		t.Fatal("expected excess explain arguments to be rejected")
	}
}


func TestLoadTrafficProbes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traffic-checks.json")
	content := `{"socks_address":"127.0.0.1:10808","probes":[{"url":"https://health.example.net/routeweaver","expected_status":200,"expected_body_contains":"northbit-ok","timeout_seconds":5}]}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil { t.Fatal(err) }
	address, probes, err := loadTrafficProbes(path)
	if err != nil { t.Fatal(err) }
	if address != "127.0.0.1:10808" || len(probes) != 1 || probes[0].Timeout != 5*time.Second {
		t.Fatalf("unexpected traffic probe config: %q %+v", address, probes)
	}
}

func TestLoadTrafficProbesRejectsUnsafeOrMalformedFiles(t *testing.T) {
	dir := t.TempDir()
	cases := []struct{name, content string}{
		{name:"public SOCKS proxy",content:`{"socks_address":"203.0.113.8:1080","probes":[{"url":"https://health.example.net","expected_status":200}]}`},
		{name:"HTTP URL",content:`{"socks_address":"127.0.0.1:1080","probes":[{"url":"http://health.example.net","expected_status":200}]}`},
		{name:"unknown field",content:`{"socks_address":"127.0.0.1:1080","probes":[{"url":"https://health.example.net","expected_status":200,"unexpected":true}]}`},
		{name:"too many probes",content:`{"socks_address":"127.0.0.1:1080","probes":[{},{},{},{},{},{},{},{},{}]}`},
		{name:"invalid timeout",content:`{"socks_address":"127.0.0.1:1080","probes":[{"url":"https://health.example.net","expected_status":200,"timeout_seconds":31}]}`},
		{name:"empty probes",content:`{"socks_address":"127.0.0.1:1080","probes":[]}`},
		{name:"trailing JSON",content:`{"socks_address":"127.0.0.1:1080","probes":[{"url":"https://health.example.net","expected_status":200}]} {}`},
	}
	for _,tc:=range cases {
		t.Run(tc.name,func(t *testing.T){
			path:=filepath.Join(dir,strings.ReplaceAll(tc.name," ","-")+".json")
			if err:=os.WriteFile(path,[]byte(tc.content),0o600);err!=nil{t.Fatal(err)}
			if _,_,err:=loadTrafficProbes(path);err==nil{t.Fatal("invalid traffic probe config was accepted")}
		})
	}
}


func seedSignedSourceStateForCLITest(t *testing.T, root string, now, builtAt time.Time) config.Source {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil { t.Fatal(err) }
	publicKeyBase64 := base64.StdEncoding.EncodeToString(publicKey)
	domains := []string{"a.example"}
	domainsJSON, err := json.Marshal(domains)
	if err != nil { t.Fatal(err) }
	domainsDigest := sha256.Sum256(domainsJSON)
	builtAtText := builtAt.UTC().Format(time.RFC3339Nano)
	message := fmt.Sprintf("snyfer-exact-list|v=%d|builtAt=%s|count=%d|sha256=%s",
		builtAt.Unix(), builtAtText, len(domains), hex.EncodeToString(domainsDigest[:]))
	signature := ed25519.Sign(privateKey, []byte(message))
	envelope, err := json.Marshal(struct {
		Version int64 `json:"version"`
		BuiltAt string `json:"builtAt"`
		Domains []string `json:"domains"`
		Signature string `json:"sig"`
	}{builtAt.Unix(), builtAtText, domains, base64.RawURLEncoding.EncodeToString(signature)})
	if err != nil { t.Fatal(err) }
	downloadedAt := builtAt.Add(time.Minute)
	canonical, evidence, err := sources.VerifySnyferSignedFeed(envelope, publicKeyBase64, 48*time.Hour, downloadedAt.Add(time.Second))
	if err != nil { t.Fatal(err) }
	parsed, err := sources.ParseDomainList(bytes.NewReader(canonical))
	if err != nil { t.Fatal(err) }
	snapshot, err := sources.SaveSnapshot(root, "feed", sources.FetchResult{
		URL: "https://feed.example/signed.json", StatusCode: 200, ContentType: "application/json",
		Body: envelope, DownloadedAt: downloadedAt, Verification: &evidence,
	})
	if err != nil { t.Fatal(err) }
	if err := sources.SaveSourceState(root, "feed", "blocked-domains", "domain-list", snapshot, parsed); err != nil { t.Fatal(err) }
	return config.Source{
		ID: "feed", Category: "blocked-domains", Format: "domain-list",
		UpdateInterval: "168h", Enabled: true,
		Signature: &config.SourceSignature{
			Type: "ed25519-snyfer-exact-list", PublicKey: publicKeyBase64,
			MaxAge: "48h", RollbackProtection: true,
		},
	}
}

func TestSourceNeedsUpdateWhenSignedLKGExceedsMaxAge(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC()
	source := seedSignedSourceStateForCLITest(t, root, now, now.Add(-72*time.Hour))
	due, err := sourceNeedsUpdate(root, source, now)
	if err != nil { t.Fatal(err) }
	if !due { t.Fatal("expired signed LKG must force a refresh even when update_interval has not elapsed") }
}

func TestSourceNeedsUpdateFailsClosedOnTamperedSignedLKG(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC()
	source := seedSignedSourceStateForCLITest(t, root, now, now.Add(-time.Hour))
	state, err := sources.LoadSourceState(root, source.ID)
	if err != nil { t.Fatal(err) }
	stamp := state.UpdatedAt.UTC().Format("20060102T150405.000000000Z")
	rawPath := filepath.Join(root, "snapshots", "raw", source.ID, stamp+"-"+state.RawSHA256[:12]+".txt")
	if err := os.WriteFile(rawPath, []byte("evil.example\n"), 0o640); err != nil { t.Fatal(err) }
	if _, err := sourceNeedsUpdate(root, source, now); err == nil || !strings.Contains(err.Error(), "snapshot hash mismatch") {
		t.Fatalf("tampered signed LKG must fail closed instead of being refreshed or consumed: %v", err)
	}
}
