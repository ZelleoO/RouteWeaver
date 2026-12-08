package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
)

// Prepare validates a release and stages a complete Xray config without
// touching the supplied live config. Existing non-empty routing rules are
// rejected because their precedence cannot be safely inferred.
func Prepare(dataRoot, configPath, xrayBinary, stageDir string) error {
	if err := aggregate.VerifyLatest(dataRoot); err != nil {
		return fmt.Errorf("verify RouteWeaver release: %w", err)
	}
	for label, path := range map[string]string{"Xray config": configPath, "Xray binary": xrayBinary} {
		info, err := os.Lstat(path)
		if err != nil { return fmt.Errorf("%s: %w", label, err) }
		if !info.Mode().IsRegular() { return fmt.Errorf("%s must be a regular file, not a symlink or special file", label) }
	}
	configBytes, err := os.ReadFile(configPath)
	if err != nil { return fmt.Errorf("read Xray config: %w", err) }
	var full map[string]json.RawMessage
	if err := json.Unmarshal(configBytes, &full); err != nil { return fmt.Errorf("decode Xray config: %w", err) }
	var outbounds []struct { Tag string `json:"tag"` }
	if raw := full["outbounds"]; len(raw) == 0 || json.Unmarshal(raw, &outbounds) != nil {
		return fmt.Errorf("Xray config must contain a valid outbounds array")
	}
	routing := make(map[string]json.RawMessage)
	if raw := full["routing"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &routing); err != nil { return fmt.Errorf("decode existing routing config: %w", err) }
		if rules := routing["rules"]; len(rules) > 0 {
			var existing []json.RawMessage
			if err := json.Unmarshal(rules, &existing); err != nil { return fmt.Errorf("decode existing routing rules: %w", err) }
			if len(existing) != 0 { return fmt.Errorf("refusing to merge: existing Xray routing rules are present; review precedence and prepare a clean config with empty routing.rules") }
		}
	}
	latestBytes, err := os.ReadFile(filepath.Join(dataRoot, "build", "latest.json"))
	if err != nil { return err }
	var latest aggregate.LatestArtifact
	if err := json.Unmarshal(latestBytes, &latest); err != nil { return err }
	releaseDir := filepath.Join(dataRoot, "build", filepath.FromSlash(latest.ReleaseDir))
	routingBytes, err := os.ReadFile(filepath.Join(releaseDir, "xray-routing.json"))
	if err != nil { return fmt.Errorf("read generated Xray routing: %w", err) }
	var fragment struct {
		Routing struct {
			DomainStrategy string `json:"domainStrategy"`
			Rules []json.RawMessage `json:"rules"`
		} `json:"routing"`
	}
	if err := json.Unmarshal(routingBytes, &fragment); err != nil { return fmt.Errorf("decode generated routing: %w", err) }
	if len(fragment.Routing.Rules) == 0 { return fmt.Errorf("generated routing contains no rules") }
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
	for _, ruleBytes := range fragment.Routing.Rules {
		var rule struct { OutboundTag string `json:"outboundTag"` }
		if err := json.Unmarshal(ruleBytes, &rule); err != nil { return fmt.Errorf("decode generated routing rule: %w", err) }
		if rule.OutboundTag == "" || !available[rule.OutboundTag] {
			return fmt.Errorf("generated routing references missing outbound tag %q", rule.OutboundTag)
		}
	}
	routing["domainStrategy"], _ = json.Marshal(fragment.Routing.DomainStrategy)
	routing["rules"], _ = json.Marshal(fragment.Routing.Rules)
	full["routing"], _ = json.Marshal(routing)
	stagedConfig, err := json.MarshalIndent(full, "", "  ")
	if err != nil { return fmt.Errorf("encode staged Xray config: %w", err) }
	stagedConfig = append(stagedConfig, '\n')

	if info, err := os.Lstat(stageDir); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 { return fmt.Errorf("staging path must be a real directory") }
		entries, err := os.ReadDir(stageDir); if err != nil { return err }
		if len(entries) != 0 { return fmt.Errorf("staging directory must be empty") }
	} else if !os.IsNotExist(err) { return err } else if err := os.MkdirAll(stageDir, 0o750); err != nil { return err }
	stageComplete := false
	defer func() { if !stageComplete { _ = os.RemoveAll(stageDir) } }()
	assetsDir := filepath.Join(stageDir, "assets")
	if err := os.Mkdir(assetsDir, 0o750); err != nil { return fmt.Errorf("create staging assets directory: %w", err) }
	for _, name := range []string{"geosite.dat", "geoip.dat"} {
		source := filepath.Join(releaseDir, name)
		data, err := os.ReadFile(source)
		if err != nil { return fmt.Errorf("read %s: %w", name, err) }
		if err := writeNew(filepath.Join(assetsDir, name), data, 0o640); err != nil { return err }
	}
	configOut := filepath.Join(stageDir, "config.json")
	if err := writeNew(configOut, stagedConfig, 0o640); err != nil { return err }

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
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		_ = os.RemoveAll(stageDir)
		if ctx.Err() != nil { return fmt.Errorf("Xray validation timed out: %w", ctx.Err()) }
		return fmt.Errorf("Xray rejected staged config: %w: %s", err, strings.TrimSpace(output.String()))
	}
	stageComplete = true
	return nil
}

func writeNew(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil { return fmt.Errorf("create staged file %s: %w", path, err) }
	if _, err := f.Write(data); err != nil { _ = f.Close(); return err }
	if err := f.Sync(); err != nil { _ = f.Close(); return err }
	return f.Close()
}
