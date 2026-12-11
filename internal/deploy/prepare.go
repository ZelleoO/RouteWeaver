package deploy

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
	"github.com/ZelleoO/RouteWeaver/internal/xray"
)

// Prepare validates a release and atomically publishes a complete Xray staging
// directory without touching the supplied live config. stageDir must not exist.
func Prepare(dataRoot, configPath, xrayBinary, stageDir string) error {
	if err := aggregate.VerifyLatest(dataRoot); err != nil {
		return fmt.Errorf("verify RouteWeaver release: %w", err)
	}
	for label, path := range map[string]string{"Xray config": configPath, "Xray binary": xrayBinary} {
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s must be a regular file, not a symlink or special file", label)
		}
		if label == "Xray config" && info.Size() > 32<<20 {
			return fmt.Errorf("Xray config exceeds 32 MiB")
		}
	}
	configBytes, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("read Xray config: %w", err)
	}
	var full map[string]json.RawMessage
	if err := json.Unmarshal(configBytes, &full); err != nil {
		return fmt.Errorf("decode Xray config: %w", err)
	}
	var outbounds []struct {
		Tag string `json:"tag"`
	}
	if raw := full["outbounds"]; len(raw) == 0 || json.Unmarshal(raw, &outbounds) != nil {
		return fmt.Errorf("Xray config must contain a valid outbounds array")
	}
	routing := make(map[string]json.RawMessage)
	if raw := full["routing"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &routing); err != nil {
			return fmt.Errorf("decode existing routing config: %w", err)
		}
		// JSON null is valid input to Unmarshal into a map and resets the
		// destination to nil. Reinitialize it before adding generated fields.
		if routing == nil {
			routing = make(map[string]json.RawMessage)
		}
		if rules := routing["rules"]; len(rules) > 0 {
			var existing []json.RawMessage
			if err := json.Unmarshal(rules, &existing); err != nil {
				return fmt.Errorf("decode existing routing rules: %w", err)
			}
			if len(existing) != 0 {
				return fmt.Errorf("refusing to merge: existing Xray routing rules are present; review precedence and prepare a clean config with empty routing.rules")
			}
		}
	}
	latestBytes, err := os.ReadFile(filepath.Join(dataRoot, "build", "latest.json"))
	if err != nil {
		return fmt.Errorf("read latest release pointer: %w", err)
	}
	var latest aggregate.LatestArtifact
	if err := json.Unmarshal(latestBytes, &latest); err != nil {
		return fmt.Errorf("decode latest release pointer: %w", err)
	}
	releaseDirName, err := latestReleaseDirectory(latest)
	if err != nil {
		return err
	}
	releaseDir := filepath.Join(dataRoot, "build", filepath.FromSlash(releaseDirName))
	routingPath := filepath.Join(releaseDir, "xray-routing.json")
	routingInfo, err := os.Lstat(routingPath)
	if err != nil {
		return fmt.Errorf("inspect generated Xray routing: %w", err)
	}
	if !routingInfo.Mode().IsRegular() || routingInfo.Mode()&os.ModeSymlink != 0 || routingInfo.Size() > 32<<20 {
		return fmt.Errorf("generated Xray routing must be a regular non-symlink file no larger than 32 MiB")
	}
	routingBytes, err := os.ReadFile(routingPath)
	if err != nil {
		return fmt.Errorf("read generated Xray routing: %w", err)
	}
	var fragment xray.RoutingFragment
	if err := json.Unmarshal(routingBytes, &fragment); err != nil {
		return fmt.Errorf("decode generated routing: %w", err)
	}
	if len(fragment.Routing.Rules) == 0 {
		return fmt.Errorf("generated routing contains no rules")
	}
	available := make(map[string]bool, len(outbounds))
	for _, outbound := range outbounds {
		if outbound.Tag == "" {
			return fmt.Errorf("Xray config contains an outbound without a tag")
		}
		if available[outbound.Tag] {
			return fmt.Errorf("Xray config contains duplicate outbound tag %q", outbound.Tag)
		}
		available[outbound.Tag] = true
	}
	for _, rule := range fragment.Routing.Rules {
		if rule.OutboundTag == "" || !available[rule.OutboundTag] {
			return fmt.Errorf("generated routing references missing outbound tag %q", rule.OutboundTag)
		}
	}
	routing["domainStrategy"], _ = json.Marshal(fragment.Routing.DomainStrategy)
	routing["rules"], _ = json.Marshal(fragment.Routing.Rules)
	full["routing"], _ = json.Marshal(routing)
	if fragment.DNS != nil {
		existingDNS := strings.TrimSpace(string(full["dns"]))
		if existingDNS != "" && existingDNS != "null" && !fragment.DNSReplaceExisting {
			return fmt.Errorf("refusing to replace existing Xray DNS config; set dns.replace_existing: true only after reviewing the current DNS policy")
		}
		if fragment.DNS.Tag == "" || len(fragment.DNS.Servers) == 0 { return fmt.Errorf("generated DNS config must include a tag and at least one server") }
		if available[fragment.DNS.Tag] { return fmt.Errorf("generated DNS tag %q collides with an existing Xray outbound tag", fragment.DNS.Tag) }
		var inbounds []struct { Tag string `json:"tag"` }
		if raw := full["inbounds"]; len(raw) > 0 && strings.TrimSpace(string(raw)) != "null" {
			if err := json.Unmarshal(raw, &inbounds); err != nil { return fmt.Errorf("decode existing Xray inbounds: %w", err) }
			for _, inbound := range inbounds { if inbound.Tag == fragment.DNS.Tag { return fmt.Errorf("generated DNS tag %q collides with an existing Xray inbound tag", fragment.DNS.Tag) } }
		}
		dnsRouted := false
		if len(fragment.Routing.Rules) > 0 {
			for _, tag := range fragment.Routing.Rules[0].InboundTag { if tag == fragment.DNS.Tag { dnsRouted = true } }
		}
		if !dnsRouted { return fmt.Errorf("DNS inboundTag rule must be the first generated routing rule for tag %q", fragment.DNS.Tag) }
		dnsBytes, err := json.Marshal(fragment.DNS)
		if err != nil { return fmt.Errorf("encode generated DNS config: %w", err) }
		full["dns"] = dnsBytes
	}
	stagedConfig, err := json.MarshalIndent(full, "", "  ")
	if err != nil {
		return fmt.Errorf("encode staged Xray config: %w", err)
	}
	stagedConfig = append(stagedConfig, '\n')

	stageDir = filepath.Clean(stageDir)
	parent := filepath.Dir(stageDir)
	base := filepath.Base(stageDir)
	if base == "." || base == string(filepath.Separator) {
		return fmt.Errorf("invalid staging directory path")
	}
	parentInfo, err := os.Lstat(parent)
	if err != nil {
		return fmt.Errorf("staging parent directory: %w", err)
	}
	if !parentInfo.IsDir() || parentInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("staging parent must be a real directory")
	}
	if _, err := os.Lstat(stageDir); err == nil {
		return fmt.Errorf("staging destination must not already exist")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect staging destination: %w", err)
	}

	tempDir, err := os.MkdirTemp(parent, "."+base+".tmp-")
	if err != nil {
		return fmt.Errorf("create temporary staging directory: %w", err)
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(tempDir)
		}
	}()
	if err := os.Chmod(tempDir, 0o700); err != nil {
		return fmt.Errorf("set staging directory permissions: %w", err)
	}
	assetsDir := filepath.Join(tempDir, "assets")
	if err := os.Mkdir(assetsDir, 0o750); err != nil {
		return fmt.Errorf("create staging assets directory: %w", err)
	}
	for _, name := range []string{"geosite.dat", "geoip.dat"} {
		source := filepath.Join(releaseDir, name)
		_, err := os.Lstat(source)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect %s: %w", name, err)
		}
		if err := copyBoundedFile(source, filepath.Join(assetsDir, name), 512<<20, 0o640); err != nil {
			return fmt.Errorf("stage %s: %w", name, err)
		}
	}
	configOut := filepath.Join(tempDir, "config.json")
	if err := writeNew(configOut, stagedConfig, 0o600); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, xrayBinary, "run", "-test", "-config", configOut)
	cmd.Env = make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "XRAY_LOCATION_ASSET=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "XRAY_LOCATION_ASSET="+assetsDir)
	// Xray config can contain UUIDs, passwords, private keys and client
	// identifiers. Never forward validator output into CLI errors or logs.
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("Xray validation timed out: %w", ctx.Err())
		}
		return fmt.Errorf("Xray rejected staged config: %w (validator output suppressed to protect configuration secrets)", err)
	}

	// Rename is atomic because the temporary and destination directories share
	// the same parent filesystem. A concurrent creator causes a safe failure.
	if err := os.Rename(tempDir, stageDir); err != nil {
		return fmt.Errorf("publish validated staging directory: %w", err)
	}
	published = true
	return nil
}

func writeNew(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("create staged file %s: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func latestReleaseDirectory(latest aggregate.LatestArtifact) (string, error) {
	if latest.SchemaVersion != "1.0" || len(latest.SHA256) != 64 {
		return "", fmt.Errorf("invalid latest release metadata")
	}
	if _, err := hex.DecodeString(latest.SHA256); err != nil {
		return "", fmt.Errorf("invalid latest bundle SHA-256: %w", err)
	}
	expected := filepath.ToSlash(filepath.Join("releases", latest.SHA256))
	if latest.ReleaseDir != expected {
		return "", fmt.Errorf("latest routing-data pointer contains an unsafe release directory")
	}
	return expected, nil
}
