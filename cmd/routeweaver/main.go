package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
	"github.com/ZelleoO/RouteWeaver/internal/config"
	"github.com/ZelleoO/RouteWeaver/internal/deploy"
	"github.com/ZelleoO/RouteWeaver/internal/geodata"
	"github.com/ZelleoO/RouteWeaver/internal/routing"
	"github.com/ZelleoO/RouteWeaver/internal/releasefeed"
	"github.com/ZelleoO/RouteWeaver/internal/sources"
	"github.com/ZelleoO/RouteWeaver/internal/trafficprobe"
	"github.com/ZelleoO/RouteWeaver/internal/updater"
	"github.com/ZelleoO/RouteWeaver/internal/threexui"
	"github.com/ZelleoO/RouteWeaver/internal/xray"
)

var version = "0.6.0-dev" // overridden by release builds with -ldflags

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version":
		fmt.Printf("RouteWeaver %s\n", version)
	case "validate-config":
		path := "config/policy.example.yaml"
		if len(os.Args) == 3 {
			path = os.Args[2]
		} else if len(os.Args) > 3 {
			usage()
			os.Exit(2)
		}
		if _, err := config.LoadPolicyFile(path); err != nil {
			fail(err)
		}
		fmt.Printf("OK: policy configuration %s is valid.\n", path)
	case "validate-sources":
		path := "config/sources.example.yaml"
		publicationMode := false
		if len(os.Args) == 3 {
			path = os.Args[2]
		} else if len(os.Args) == 4 && os.Args[2] == "--publication" {
			publicationMode = true
			path = os.Args[3]
		} else if len(os.Args) > 3 {
			usage()
			os.Exit(2)
		}
		registry, err := config.LoadSourceFile(path)
		if err != nil {
			fail(err)
		}
		if publicationMode {
			if err := registry.ValidateForPublication(); err != nil {
				fail(err)
			}
			fmt.Printf("OK: source registry %s is valid for public redistribution.\n", path)
		} else {
			fmt.Printf("OK: source registry %s is valid for local use.\n", path)
		}
	case "fetch-source":
		if len(os.Args) < 3 || len(os.Args) > 5 {
			usage()
			os.Exit(2)
		}
		sourcesPath := "config/sources.example.yaml"
		root := "."
		if len(os.Args) >= 4 {
			sourcesPath = os.Args[3]
		}
		if len(os.Args) == 5 {
			root = os.Args[4]
		}
		registry, err := config.LoadSourceFile(sourcesPath)
		if err != nil {
			fail(err)
		}
		var selected *config.Source
		for i := range registry.Sources {
			if registry.Sources[i].ID == os.Args[2] {
				selected = &registry.Sources[i]
				break
			}
		}
		if selected == nil {
			fail(fmt.Errorf("source %q was not found", os.Args[2]))
		}
		result, err := sources.IngestWithFallback(context.Background(), root, *selected, registry.Settings)
		if err != nil {
			fail(err)
		}
		if result.UsedPrevious {
			fmt.Printf("WARNING: source %s failed; previous successful data is being reused. Error: %s\n", selected.ID, result.LastError)
		} else {
			fmt.Printf("OK: source %s fetched and parsed. Entries: %d; unique: %d; duplicates: %d; rejected: %d\nRaw snapshot: %s\n",
				selected.ID, result.Stats.InputEntries, result.Stats.UniqueEntries, result.Stats.Duplicates, result.Stats.RejectedEntries, result.Snapshot.DataPath)
		}
	case "build", "update":
		sourcesPath, root, policyPath, err := parseBuildArgs(os.Args[2:])
		if err != nil {
			usage()
			os.Exit(2)
		}
		updateSources := os.Args[1] == "update"
		if err := runBuild(sourcesPath, root, policyPath, updateSources); err != nil {
			fail(err)
		}
	case "update-check":
		repository := "ZelleoO/RouteWeaver"
		if len(os.Args) == 3 {
			repository = os.Args[2]
		} else if len(os.Args) > 3 {
			usage()
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		result, err := updater.Check(ctx, repository, version, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			fail(err)
		}
		printUpdateCheck(os.Stdout, result)
	case "self-update":
		repository := "ZelleoO/RouteWeaver"
		if len(os.Args) == 3 {
			repository = os.Args[2]
		} else if len(os.Args) > 3 {
			usage()
			os.Exit(2)
		}
		executable, err := os.Executable()
		if err != nil {
			fail(fmt.Errorf("locate current RouteWeaver executable: %w", err))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		if err := runSelfUpdate(ctx, repository, version, executable, runtime.GOOS, runtime.GOARCH, nil, os.Stdout); err != nil {
			fail(err)
		}
	case "rollback-self-update":
		if len(os.Args) != 2 {
			usage()
			os.Exit(2)
		}
		executable, err := os.Executable()
		if err != nil {
			fail(fmt.Errorf("locate current RouteWeaver executable: %w", err))
		}
		if err := runRollbackSelfUpdate(executable, os.Stdout); err != nil {
			fail(err)
		}
	case "download-data":
		repository, root, err := parseDownloadArgs(os.Args[2:])
		if err != nil {
			usage()
			os.Exit(2)
		}
		result, err := releasefeed.DownloadLatest(context.Background(), repository, root)
		if err != nil {
			fail(err)
		}
		printDownloadResult(os.Stdout, result)
	case "verify":
		root := "."
		if len(os.Args) == 3 { root = os.Args[2] } else if len(os.Args) > 3 { usage(); os.Exit(2) }
		if err := aggregate.VerifyLatest(root); err != nil { fail(err) }
		fmt.Printf("OK: latest artifact release in %s passed checksum and bundle verification.\n", root)
	case "diagnose-3xui":
		if len(os.Args) != 3 { usage(); os.Exit(2) }
		token, err := read3XUIToken()
		if err != nil { fail(err) }
		panelURL, err := resolve3XUIBaseURL(os.Args[2])
		if err != nil { fail(err) }
		client, err := threexui.NewClient(panelURL, token, nil)
		if err != nil { fail(err) }
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		template, err := client.GetXrayTemplate(ctx)
		if err != nil { fail(err) }
		findings, err := threexui.DiagnoseTemplate(template)
		if err != nil { fail(err) }
		if len(findings) == 0 {
			fmt.Println("OK: no known 3x-ui compatibility blockers detected. This is not a production E2E approval.")
			return
		}
		fmt.Printf("3x-ui compatibility findings: %d\n", len(findings))
		for _, finding := range findings {
			fmt.Printf("%s [%s] %s\n", finding.Level, finding.Code, finding.Message)
		}
		fmt.Println("No changes were sent to the panel. Resolve findings manually, then run diagnose-3xui again.")
	case "probe-xray":
		if len(os.Args) != 6 {
			usage()
			os.Exit(2)
		}
		expectedStatus, err := strconv.Atoi(os.Args[4])
		if err != nil || expectedStatus < 200 || expectedStatus > 599 {
			fail(errors.New("expected HTTP status must be between 200 and 599"))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		result, err := trafficprobe.HTTPSViaSOCKS(ctx, os.Args[2], trafficprobe.HTTPSProbe{
			URL: os.Args[3], ExpectedStatus: expectedStatus,
			ExpectedBodyContains: os.Args[5], Timeout: 10*time.Second,
		})
		if err != nil {
			fail(err)
		}
		fmt.Printf("OK: HTTPS traffic delivered through Xray SOCKS5. HTTP %d; %s; %s.\n",
			result.StatusCode, result.TLSVersion, result.Duration.Round(time.Millisecond))
	case "route-test-3xui":
		if len(os.Args) < 6 || len(os.Args) > 8 { usage(); os.Exit(2) }
		token, err := read3XUIToken()
		if err != nil { fail(err) }
		panelURL, err := resolve3XUIBaseURL(os.Args[2])
		if err != nil { fail(err) }
		client, err := threexui.NewClient(panelURL, token, nil)
		if err != nil { fail(err) }
		destination := os.Args[4]
		request := threexui.RouteTestRequest{Port:443,Network:"tcp"}
		if os.Args[3] == "domain" { request.Domain = destination } else if os.Args[3] == "ip" { if _, parseErr := netip.ParseAddr(destination); parseErr != nil { fail(errors.New("destination is not a valid IP address")) }; request.IP = destination } else { fail(errors.New("destination type must be domain or ip")) }
		if len(os.Args) >= 7 { request.Network = os.Args[6] }
		if len(os.Args) == 8 {
			port, parseErr := strconv.Atoi(os.Args[7])
			if parseErr != nil || port < 1 || port > 65535 { fail(errors.New("port must be between 1 and 65535")) }
			request.Port = port
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		template, err := client.GetXrayTemplate(ctx)
		if err != nil { fail(err) }
		result, err := client.TestRoute(ctx, request)
		if err != nil { fail(err) }
		selected := result.OutboundTag
		if !result.Matched {
			if len(template.OutboundTags) == 0 { fail(errors.New("panel template has no default outbound")) }
			selected = template.OutboundTags[0]
		}
		fmt.Printf("Live Xray decision: %s; matched rule: %t; balancers: %s\n", selected, result.Matched, strings.Join(result.GroupTags, ", "))
		if selected != os.Args[5] { fail(fmt.Errorf("expected outbound %q, got %q", os.Args[5], selected)) }
		fmt.Println("OK: active Xray router selected the expected outbound. No traffic was sent to the destination.")
	case "setup-3xui":
		if len(os.Args) != 2 {
			usage()
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		discovery, err := threexui.DiscoverLocal(ctx)
		if err != nil {
			fail(err)
		}
		token, err := read3XUIToken()
		if err != nil {
			fail(err)
		}
		client, err := threexui.NewClient(discovery.BaseURL, token, nil)
		if err != nil {
			fail(err)
		}
		template, err := client.GetXrayTemplate(ctx)
		if err != nil {
			fail(fmt.Errorf("read-only connection to the discovered local 3x-ui panel failed: %w", err))
		}
		findings, err := threexui.DiagnoseTemplate(template)
		if err != nil {
			fail(err)
		}
		fmt.Printf("OK: local 3x-ui discovered and inspected. Port: %d; inbounds: %d; outbounds: %d; routing rules: %d. Panel path and configuration values were not printed.\n",
			discovery.Port, template.InboundCount, len(template.OutboundTags), template.RoutingRuleCount)
		if len(findings) == 0 {
			fmt.Println("No known RouteWeaver compatibility blockers detected. No panel changes were made.")
			return
		}
		fmt.Printf("Compatibility findings: %d\n", len(findings))
		for _, finding := range findings {
			fmt.Printf("%s [%s]\n", finding.Level, finding.Code)
		}
		fmt.Println("Read-only setup finished. No panel configuration, VPN, DNS, firewall, or service state was changed.")
	case "inspect-3xui":
		if len(os.Args) != 3 {
			usage()
			os.Exit(2)
		}
		token, err := read3XUIToken()
		if err != nil { fail(err) }
		panelURL, err := resolve3XUIBaseURL(os.Args[2])
		if err != nil { fail(err) }
		client, err := threexui.NewClient(panelURL, token, nil)
		if err != nil {
			fail(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		template, err := client.GetXrayTemplate(ctx)
		if err != nil {
			fail(err)
		}
		fmt.Printf("OK: connected to 3x-ui. Inbounds: %d; outbounds: %d; existing routing rules: %d\n",
			template.InboundCount, len(template.OutboundTags), template.RoutingRuleCount)
		fmt.Printf("Outbound tags: %s\n", strings.Join(template.OutboundTags, ", "))
	case "plan-3xui":
		if len(os.Args) != 5 {
			usage()
			os.Exit(2)
		}
		token, err := read3XUIToken()
		if err != nil { fail(err) }
		panelURL, err := resolve3XUIBaseURL(os.Args[2])
		if err != nil { fail(err) }
		client, err := threexui.NewClient(panelURL, token, nil)
		if err != nil {
			fail(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		template, err := client.GetXrayTemplate(ctx)
		if err != nil {
			fail(err)
		}
		dataRoot := os.Args[3]
		if err := aggregate.VerifyLatest(dataRoot); err != nil {
			fail(fmt.Errorf("verify local routing-data bundle: %w", err))
		}
		latestBytes, err := os.ReadFile(filepath.Join(dataRoot, "build", "latest.json"))
		if err != nil {
			fail(fmt.Errorf("read latest routing-data pointer: %w", err))
		}
		var latest aggregate.LatestArtifact
		if err := json.Unmarshal(latestBytes, &latest); err != nil {
			fail(fmt.Errorf("decode latest routing-data pointer: %w", err))
		}
		releaseDir := filepath.Clean(filepath.FromSlash(latest.ReleaseDir))
		if filepath.IsAbs(releaseDir) || releaseDir == "." || releaseDir == ".." ||
			strings.HasPrefix(releaseDir, ".."+string(filepath.Separator)) ||
			!strings.HasPrefix(releaseDir, "releases"+string(filepath.Separator)) {
			fail(errors.New("latest routing-data pointer contains an unsafe release directory"))
		}
		routingPath := filepath.Join(dataRoot, "build", releaseDir, "xray-routing.json")
		routingInfo, err := os.Lstat(routingPath)
		if err != nil {
			fail(fmt.Errorf("inspect generated routing file: %w", err))
		}
		if !routingInfo.Mode().IsRegular() || routingInfo.Mode()&os.ModeSymlink != 0 || routingInfo.Size() > 32<<20 {
			fail(errors.New("generated routing file must be a regular non-symlink file no larger than 32 MiB"))
		}
		generated, err := os.ReadFile(routingPath)
		if err != nil {
			fail(fmt.Errorf("read generated routing file: %w", err))
		}
		preview, err := threexui.BuildRoutingPreview(template, generated)
		if err != nil {
			fail(err)
		}
		outputPath, err := writePrivatePreview(os.Args[4], preview.Config)
		if err != nil {
			fail(err)
		}
		fmt.Printf("OK: read-only 3x-ui preview created: %s\nRules added: %d; outbounds: %s\nNo changes were sent to the panel. Protect this file: it contains the full Xray config.\n",
			outputPath, preview.AddedRules, strings.Join(preview.OutboundTags, ", "))
	case "apply-3xui":
		if (len(os.Args) != 8 && len(os.Args) != 9) || os.Args[2] != "--confirm" {
			usage()
			os.Exit(2)
		}
		token, err := read3XUIToken()
		if err != nil { fail(err) }
		panelURL, err := resolve3XUIBaseURL(os.Args[3])
		if err != nil { fail(err) }
		client, err := threexui.NewClient(panelURL, token, nil)
		if err != nil { fail(err) }
		previewPath, xrayBinary := os.Args[5], os.Args[6]
		info, err := os.Lstat(previewPath)
		if err != nil { fail(fmt.Errorf("inspect preview: %w", err)) }
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 32<<20 {
			fail(errors.New("preview must be a regular non-symlink file no larger than 32 MiB"))
		}
		previewBytes, err := os.ReadFile(previewPath)
		if err != nil { fail(fmt.Errorf("read preview: %w", err)) }
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		currentTemplate, err := client.GetXrayTemplate(ctx)
		if err != nil { fail(fmt.Errorf("read current panel template: %w", err)) }
		generatedRouting, err := readVerifiedRouting(os.Args[4])
		if err != nil { fail(err) }
		if err := threexui.ValidatePreviewMatches(currentTemplate, generatedRouting, previewBytes); err != nil {
			fail(fmt.Errorf("preview integrity check failed; panel was not changed: %w", err))
		}
		if err := validatePreviewBytes(os.Args[4], previewBytes, xrayBinary); err != nil {
			fail(fmt.Errorf("offline Xray validation failed; panel was not changed: %w", err))
		}
		assetDir, err := deploy.ResolveAssetDirectoryForService(ctx, "x-ui.service", xrayBinary)
		if err != nil { fail(fmt.Errorf("discover the local 3x-ui Xray asset directory: %w", err)) }
		installedGeoData, err := deploy.InstallGeoData(os.Args[4], assetDir)
		if err != nil {
			fail(fmt.Errorf("install versioned GeoData before panel update: %w", err))
		}
		if err := client.ValidateGeoDataConfig(ctx, previewBytes); err != nil {
			fail(fmt.Errorf("3x-ui cannot resolve the installed RouteWeaver GeoData; panel was not changed: %w", err))
		}
		var routeAssertions []threexui.RouteAssertion
		if len(os.Args) == 9 {
			routeAssertions, err = loadRouteAssertions(os.Args[8])
			if err != nil { fail(err) }
		}
		result, err := threexui.ApplyWithRouteAssertions(ctx, client, threexui.Template{RawConfig: previewBytes}, os.Args[7], routeAssertions)
		if err != nil { fail(err) }
		fmt.Printf("OK: 3x-ui template applied and verified. Xray state: %s. Route assertions: %d. GeoData files: %s. Backup: %s. Backup SHA-256: %s\n",
			result.RuntimeState, len(routeAssertions), strings.Join(installedGeoData, ", "), result.BackupPath, result.BackupSHA256)
	case "validate-3xui-preview":
		if len(os.Args) != 5 { usage(); os.Exit(2) }
		if err := deploy.ValidateConfig(os.Args[2], os.Args[3], os.Args[4]); err != nil { fail(err) }
		fmt.Println("OK: full 3x-ui preview accepted by the supplied Xray binary. No live configuration was changed.")
	case "prepare-xray":
		if len(os.Args) != 6 { usage(); os.Exit(2) }
		if err := deploy.Prepare(os.Args[2], os.Args[3], os.Args[4], os.Args[5]); err != nil { fail(err) }
		fmt.Printf("OK: staged Xray config validated in %s. Live configuration was not changed.\n", os.Args[5])
	case "activate-xray":
		if (len(os.Args) != 8 && len(os.Args) != 9) || os.Args[2] != "--confirm" {
			usage()
			os.Exit(2)
		}
		service, err := deploy.NewSystemdServiceController(os.Args[7])
		if err != nil { fail(err) }
		var socksAddress string
		var probes []trafficprobe.HTTPSProbe
		if len(os.Args) == 9 {
			socksAddress, probes, err = loadTrafficProbes(os.Args[8])
			if err != nil { fail(err) }
		}
		timeout := 2*time.Minute
		if len(probes) > 0 { timeout = 5*time.Minute }
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		var verifier deploy.ActivationVerifier
		if len(probes) > 0 {
			verifier = func(verifyCtx context.Context) error {
				for i, probe := range probes {
					result, probeErr := trafficprobe.HTTPSViaSOCKS(verifyCtx, socksAddress, probe)
					if probeErr != nil { return fmt.Errorf("HTTPS probe %d failed: %w", i+1, probeErr) }
					fmt.Printf("PASS traffic probe %d: HTTP %d, %s, %s\n", i+1, result.StatusCode, result.TLSVersion, result.Duration.Round(time.Millisecond))
				}
				return nil
			}
		}
		if err := deploy.ActivateWithVerifier(ctx, os.Args[3], os.Args[4], os.Args[5], os.Args[6], service, verifier); err != nil { fail(err) }
		fmt.Printf("OK: Xray directory activated; systemd health and %d traffic probes passed. Previous complete bundle retained at %s.\n", len(probes), os.Args[5])
	case "rollback-xray":
		if len(os.Args) != 8 || os.Args[2] != "--confirm" {
			usage()
			os.Exit(2)
		}
		service, err := deploy.NewSystemdServiceController(os.Args[7])
		if err != nil { fail(err) }
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := deploy.Activate(ctx, os.Args[3], os.Args[4], os.Args[5], os.Args[6], service); err != nil { fail(err) }
		fmt.Printf("OK: previous Xray bundle restored. The replaced bundle was retained at %s.\n", os.Args[5])
	case "recover-xray":
		if len(os.Args) != 6 || os.Args[2] != "--confirm" {
			usage()
			os.Exit(2)
		}
		service, err := deploy.NewSystemdServiceController(os.Args[5])
		if err != nil { fail(err) }
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := deploy.RecoverActivation(ctx, os.Args[3], os.Args[4], service); err != nil { fail(err) }
		fmt.Println("OK: interrupted Xray activation was recovered and service health was checked.")
	case "validate-lists":
		policyPath, err := parsePolicyPath(os.Args[2:])
		if err != nil {
			usage()
			fail(err)
		}
		policy, _, err := routing.LoadPolicy(".", policyPath)
		if err != nil {
			fail(err)
		}
		fmt.Printf("OK: override lists loaded and validated. Private prefixes: %d.\n", len(policy.PrivatePrefixes))
	case "explain":
		kind, value, policyPath, err := parseExplainArgs(os.Args[2:])
		if err != nil {
			usage()
			fail(err)
		}
		policy, _, err := routing.LoadPolicy(".", policyPath)
		if err != nil {
			fail(err)
		}
		var decision routing.Decision
		switch kind {
		case "domain":
			var matched bool
			decision, matched = policy.DecideDomain(value)
			if !matched {
				fail(fmt.Errorf("invalid domain: %q", value))
			}
		case "ip":
			addr, err := netip.ParseAddr(value)
			if err != nil {
				fail(fmt.Errorf("invalid IP address %q: %w", value, err))
			}
			decision = policy.DecideIP(addr)
		default:
			usage()
			os.Exit(2)
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(decision); err != nil {
			fail(err)
		}
	default:
		usage()
		os.Exit(2)
	}
}

func runSelfUpdate(ctx context.Context, repository, currentVersion, executablePath, goos, goarch string, client *http.Client, output io.Writer) error {
	return runSelfUpdateWithInstaller(ctx, repository, currentVersion, executablePath, goos, goarch, client, output, updater.Install)
}

func runSelfUpdateWithInstaller(ctx context.Context, repository, currentVersion, executablePath, goos, goarch string, client *http.Client, output io.Writer, install func(context.Context, string, string, string, string, string, *http.Client) error) error {
	if install == nil {
		return errors.New("self-update installer is required")
	}
	if err := install(ctx, repository, currentVersion, executablePath, goos, goarch, client); err != nil {
		if errors.Is(err, updater.ErrAlreadyLatest) {
			_, writeErr := fmt.Fprintf(output, "RouteWeaver %s is already up to date.\n", currentVersion)
			return writeErr
		}
		if errors.Is(err, updater.ErrUpdateScheduled) {
			_, writeErr := fmt.Fprintf(output, "Windows update staged. The helper will replace the executable after this process exits. Restart RouteWeaver and inspect %s.update-result.json if needed.\n", executablePath)
			return writeErr
		}
		return err
	}
	_, err := fmt.Fprintf(output, "RouteWeaver updated to the latest stable release. Previous binary retained at %s.previous\n", executablePath)
	return err
}

func runRollbackSelfUpdate(executablePath string, output io.Writer) error {
	if err := updater.Rollback(executablePath); err != nil {
		if errors.Is(err, updater.ErrUpdateScheduled) {
			_, writeErr := fmt.Fprintf(output, "Windows rollback staged. The helper will restore the previous executable after this process exits. Current binary will be retained at %s.failed.\n", executablePath)
			return writeErr
		}
		return err
	}
	_, err := fmt.Fprintln(output, "Previous RouteWeaver binary restored.")
	return err
}

func parsePolicyPath(args []string) (string, error) {
	if len(args) > 1 {
		return "", fmt.Errorf("validate-lists accepts at most one policy path")
	}
	if len(args) == 1 {
		return args[0], nil
	}
	return "config/policy.example.yaml", nil
}

func parseExplainArgs(args []string) (kind, value, policyPath string, err error) {
	if len(args) != 2 && len(args) != 3 {
		return "", "", "", fmt.Errorf("explain requires a destination type, value, and optional policy path")
	}
	policyPath = "config/policy.example.yaml"
	if len(args) == 3 {
		policyPath = args[2]
	}
	return args[0], args[1], policyPath, nil
}

func parseBuildArgs(args []string) (sourcesPath, root, policyPath string, err error) {
	if len(args) > 3 {
		return "", "", "", fmt.Errorf("too many build arguments")
	}
	sourcesPath = "config/sources.example.yaml"
	root = "."
	policyPath = "config/policy.example.yaml"
	if len(args) >= 1 {
		sourcesPath = args[0]
	}
	if len(args) >= 2 {
		root = args[1]
	}
	if len(args) == 3 {
		policyPath = args[2]
	}
	return sourcesPath, root, policyPath, nil
}

func parseDownloadArgs(args []string) (repository, root string, err error) {
	if len(args) > 2 {
		return "", "", fmt.Errorf("too many download-data arguments")
	}
	repository = "ZelleoO/RouteWeaver"
	root = "."
	if len(args) >= 1 {
		repository = args[0]
	}
	if len(args) == 2 {
		root = args[1]
	}
	if !strings.Contains(repository, "/") {
		return "", "", fmt.Errorf("repository must be in owner/name form")
	}
	return repository, root, nil
}

func sourceNeedsUpdate(root string, source config.Source, now time.Time) (bool, error) {
	interval, err := time.ParseDuration(source.UpdateInterval)
	if err != nil || interval < time.Hour {
		return false, fmt.Errorf("update_interval must be at least 1h")
	}
	state, err := sources.LoadSourceState(root, source.ID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		return false, fmt.Errorf("load previous source state: %w", err)
	}
	if state.Category != source.Category || state.Format != source.Format {
		return true, nil
	}
	if err := sources.ValidateCachedSourceState(root, source, state, now.UTC()); err != nil {
		if errors.Is(err, sources.ErrCachedSourceStale) {
			return true, nil
		}
		return false, fmt.Errorf("validate cached source state: %w", err)
	}
	return now.Sub(state.UpdatedAt) >= interval, nil
}

func runBuild(sourcesPath, root, policyPath string, updateSources bool) error {
	policyConfig, err := config.LoadPolicyFile(policyPath)
	if err != nil {
		return err
	}
	registry, err := config.LoadSourceFile(sourcesPath)
	if err != nil {
		return err
	}

	var inputs []aggregate.SourceData
	for _, source := range registry.Sources {
		if !source.Enabled {
			continue
		}
		if updateSources {
			due, err := sourceNeedsUpdate(root, source, time.Now())
			if err != nil {
				return fmt.Errorf("check update interval for source %q: %w", source.ID, err)
			}
			if !due {
				fmt.Printf("Skipped source %s: update interval has not elapsed\n", source.ID)
			} else {
				result, err := sources.IngestWithFallback(context.Background(), root, source, registry.Settings)
				if err != nil {
					return fmt.Errorf("update source %q: %w", source.ID, err)
				}
				if result.UsedPrevious {
					fmt.Fprintf(os.Stderr, "ROUTEWEAVER_SOURCE_FALLBACK source=%s\n", source.ID)
					fmt.Fprintf(os.Stderr, "WARNING: source %s failed; reusing previous successful data: %s\n", source.ID, result.LastError)
				} else {
					fmt.Printf("Updated source %s: %d unique entries; %d rejected\n", source.ID, result.Stats.UniqueEntries, result.Stats.RejectedEntries)
				}
			}
		}
		state, err := sources.LoadSourceState(root, source.ID)
		if err != nil {
			return fmt.Errorf("source %q has no usable successful state: %w; run fetch-source or update first", source.ID, err)
		}
		if err := sources.ValidateCachedSourceState(root, source, state, time.Now().UTC()); err != nil {
			return fmt.Errorf("source %q cached state integrity/freshness validation failed: %w", source.ID, err)
		}
		if state.Category != source.Category || state.Format != source.Format {
			return fmt.Errorf("source %q cached state does not match configured category/format; fetch it again", source.ID)
		}
		var licenseEvidence, localUseEvidence *aggregate.LicenseEvidenceInfo
		if evidence := source.License.Evidence; evidence != nil {
			licenseEvidence = &aggregate.LicenseEvidenceInfo{
				Type: evidence.Type, URL: evidence.URL, Scope: evidence.Scope, ReviewedAt: evidence.ReviewedAt,
			}
		}
		if evidence := source.License.LocalUseEvidence; evidence != nil {
			localUseEvidence = &aggregate.LicenseEvidenceInfo{
				Type: evidence.Type, URL: evidence.URL, Scope: evidence.Scope, ReviewedAt: evidence.ReviewedAt,
			}
		}
		inputs = append(inputs, aggregate.SourceData{
			SourceID: source.ID, Category: source.Category, Format: state.Format,
			URL: source.URL, UpdatedAt: state.UpdatedAt.UTC().Format(time.RFC3339),
			RawSHA256: state.RawSHA256, LicenseName: source.License.Name,
			LicenseURL: source.License.URL, LocalUseAllowed: source.License.LocalUseAllowed,
			LocalUseEvidence: localUseEvidence, LicenseEvidence: licenseEvidence, Attribution: source.License.Attribution,
			AttributionRequired: source.License.AttributionRequired,
			RedistributionAllowed: source.License.RedistributionAllowed,
			CommercialUseAllowed: source.License.CommercialUseAllowed,
			ShareAlike: source.License.ShareAlike,
			Parsed: state.Parsed,
		})
	}

	effectivePolicy, _, err := routing.LoadPolicy(".", policyPath)
	if err != nil {
		return fmt.Errorf("load routing policy and manual overrides: %w", err)
	}
	inputs = append(inputs, aggregate.FromManualOverrides(effectivePolicy)...)
	for _, prefix := range effectivePolicy.PrivatePrefixes {
		if prefix.Addr().Is4() { policyConfig.Private.IPv4 = append(policyConfig.Private.IPv4, prefix.String()) } else { policyConfig.Private.IPv6 = append(policyConfig.Private.IPv6, prefix.String()) }
	}
	if len(inputs) == 0 {
		return fmt.Errorf("no enabled sources or manual overrides are configured")
	}

	result, err := aggregate.Build(inputs)
	if err != nil {
		return err
	}
	if !result.CanPublish {
		reportPath, reportErr := aggregate.WriteConflictReport(root, result)
		if reportErr != nil {
			return reportErr
		}
		return fmt.Errorf("unresolved external source conflicts; review %s", reportPath)
	}
	geoAssets, err := geodata.EncodeWithPrivate(result, effectivePolicy.PrivatePrefixes)
	if err != nil {
		return fmt.Errorf("generate Xray GeoData: %w", err)
	}
	result.GeoSiteAlias = geodata.ResourceAlias(geoAssets.GeoSite)
	result.GeoIPAlias = geodata.ResourceAlias(geoAssets.GeoIP)
	routingJSON, err := xray.GenerateRoutingWithAliases(policyConfig, result, result.GeoSiteAlias, result.GeoIPAlias)
	if err != nil {
		return err
	}
	written, err := aggregate.WriteArtifactsWithAssets(root, result, routingJSON, geoAssets.GeoSite, geoAssets.GeoIP)
	if err != nil {
		return fmt.Errorf("%w; conflict report: %s", err, written.ReportPath)
	}
	resolved := 0
	for _, conflict := range result.Conflicts {
		if conflict.Resolved {
			resolved++
		}
	}
	fmt.Printf("OK: build completed. Sources: %d; resolved conflicts: %d\nAggregation: %s\nXray routing: %s\nGeoSite: %s\nGeoIP: %s\nManifest: %s\nChecksums: %s\n",
		len(inputs), resolved, written.AggregationPath, written.XrayRoutingPath, written.GeoSitePath, written.GeoIPPath, written.ManifestPath, written.ChecksumsPath)
	return nil
}

func readVerifiedRouting(dataRoot string) ([]byte, error) {
	if err := aggregate.VerifyLatest(dataRoot); err != nil {
		return nil, fmt.Errorf("verify local routing-data bundle: %w", err)
	}
	latestBytes, err := os.ReadFile(filepath.Join(dataRoot, "build", "latest.json"))
	if err != nil { return nil, fmt.Errorf("read latest routing-data pointer: %w", err) }
	var latest aggregate.LatestArtifact
	if err := json.Unmarshal(latestBytes, &latest); err != nil { return nil, fmt.Errorf("decode latest routing-data pointer: %w", err) }
	releaseDir := filepath.Clean(filepath.FromSlash(latest.ReleaseDir))
	if filepath.IsAbs(releaseDir) || releaseDir == "." || releaseDir == ".." ||
		strings.HasPrefix(releaseDir, ".."+string(filepath.Separator)) ||
		!strings.HasPrefix(releaseDir, "releases"+string(filepath.Separator)) {
		return nil, errors.New("latest routing-data pointer contains an unsafe release directory")
	}
	routingPath := filepath.Join(dataRoot, "build", releaseDir, "xray-routing.json")
	info, err := os.Lstat(routingPath)
	if err != nil { return nil, fmt.Errorf("inspect generated routing file: %w", err) }
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 32<<20 {
		return nil, errors.New("generated routing file must be a regular non-symlink file no larger than 32 MiB")
	}
	data, err := os.ReadFile(routingPath)
	if err != nil { return nil, fmt.Errorf("read generated routing file: %w", err) }
	return data, nil
}

func validatePreviewBytes(dataRoot string, preview []byte, xrayBinary string) error {
	file, err := os.CreateTemp("", "routeweaver-3xui-preview-*.json")
	if err != nil { return fmt.Errorf("create private validation copy: %w", err) }
	path := file.Name()
	defer os.Remove(path)
	if err := file.Chmod(0o600); err != nil { _ = file.Close(); return errors.New("cannot protect temporary preview copy") }
	if _, err := file.Write(preview); err != nil { _ = file.Close(); return errors.New("cannot write temporary preview copy") }
	if err := file.Sync(); err != nil { _ = file.Close(); return errors.New("cannot sync temporary preview copy") }
	if err := file.Close(); err != nil { return errors.New("cannot close temporary preview copy") }
	return deploy.ValidateConfig(dataRoot, path, xrayBinary)
}

func writePrivatePreview(path string, data []byte) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve preview output path: %w", err)
	}
	parent := filepath.Dir(absolute)
	parentInfo, err := os.Lstat(parent)
	if err != nil {
		return "", fmt.Errorf("preview output directory: %w", err)
	}
	if !parentInfo.IsDir() || parentInfo.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("preview output parent must be a real directory")
	}
	file, err := os.OpenFile(absolute, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("create preview file without overwriting existing files: %w", err)
	}
	complete := false
	defer func() {
		_ = file.Close()
		if !complete {
			_ = os.Remove(absolute)
		}
	}()
	if err := file.Chmod(0o600); err != nil {
		return "", fmt.Errorf("restrict preview file permissions: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		return "", fmt.Errorf("write preview file: %w", err)
	}
	if err := file.Sync(); err != nil {
		return "", fmt.Errorf("sync preview file: %w", err)
	}
	if err := file.Close(); err != nil {
		return "", fmt.Errorf("close preview file: %w", err)
	}
	complete = true
	return absolute, nil
}


type trafficProbeFile struct {
	SOCKSAddress string `json:"socks_address"`
	Probes []trafficProbeEntry `json:"probes"`
}

type trafficProbeEntry struct {
	URL string `json:"url"`
	ExpectedStatus int `json:"expected_status"`
	ExpectedBodyContains string `json:"expected_body_contains,omitempty"`
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
}

func loadTrafficProbes(path string) (string, []trafficprobe.HTTPSProbe, error) {
	info, err := os.Lstat(path)
	if err != nil { return "", nil, fmt.Errorf("inspect traffic checks: %w", err) }
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 64<<10 {
		return "", nil, errors.New("traffic checks must be a regular non-symlink file no larger than 64 KiB")
	}
	data, err := os.ReadFile(path)
	if err != nil { return "", nil, fmt.Errorf("read traffic checks: %w", err) }
	var file trafficProbeFile
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil { return "", nil, fmt.Errorf("decode traffic checks: %w", err) }
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF { return "", nil, errors.New("traffic checks contain trailing JSON data") }
	if err := trafficprobe.ValidateSOCKSAddress(file.SOCKSAddress); err != nil { return "", nil, err }
	if len(file.Probes) == 0 || len(file.Probes) > 8 {
		return "", nil, errors.New("traffic checks must contain between 1 and 8 HTTPS probes")
	}
	probes := make([]trafficprobe.HTTPSProbe, 0, len(file.Probes))
	for i, entry := range file.Probes {
		timeout := entry.TimeoutSeconds
		if timeout == 0 { timeout = 10 }
		if timeout < 1 || timeout > 30 {
			return "", nil, fmt.Errorf("traffic probe %d timeout_seconds must be between 1 and 30", i+1)
		}
		probe := trafficprobe.HTTPSProbe{
			URL: entry.URL, ExpectedStatus: entry.ExpectedStatus,
			ExpectedBodyContains: entry.ExpectedBodyContains,
			Timeout: time.Duration(timeout) * time.Second,
		}
		if err := trafficprobe.ValidateHTTPSProbe(probe); err != nil {
			return "", nil, fmt.Errorf("traffic probe %d: %w", i+1, err)
		}
		probes = append(probes, probe)
	}
	return file.SOCKSAddress, probes, nil
}

func loadRouteAssertions(path string) ([]threexui.RouteAssertion, error) {
	info, err := os.Lstat(path)
	if err != nil { return nil, fmt.Errorf("inspect route checks: %w", err) }
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 1<<20 {
		return nil, errors.New("route checks must be a regular non-symlink file no larger than 1 MiB")
	}
	data, err := os.ReadFile(path)
	if err != nil { return nil, fmt.Errorf("read route checks: %w", err) }
	var file struct {
		Checks []threexui.RouteAssertion `json:"checks"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil { return nil, fmt.Errorf("decode route checks: %w", err) }
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF { return nil, errors.New("route checks contain trailing JSON data") }
	if len(file.Checks) == 0 { return nil, errors.New("route checks file must contain at least one check") }
	if len(file.Checks) > 128 { return nil, errors.New("route checks file exceeds 128 assertions") }
	return file.Checks, nil
}

func printUpdateCheck(w io.Writer, result updater.Result) {
	if !result.UpdateAvailable {
		fmt.Fprintf(w, "RouteWeaver %s is up to date (latest stable: %s).\n", result.CurrentVersion, result.LatestVersion)
		return
	}
	fmt.Fprintf(w, "RouteWeaver update available: %s -> %s\n", result.CurrentVersion, result.LatestVersion)
	fmt.Fprintf(w, "Platform archive: %s (%d bytes)\n", result.AssetName, result.AssetSize)
	fmt.Fprintf(w, "Archive URL: %s\nChecksums: %s\n", result.AssetURL, result.ChecksumsURL)
	fmt.Fprintln(w, "Note: SHA256SUMS detects accidental corruption but does not authenticate the publisher.")
}

func printDownloadResult(w io.Writer, result releasefeed.Result) {
	fmt.Fprintf(w, "OK: downloaded and verified %s routing data from %s. Files: %d; bytes: %d; bundle: %s\n",
		result.Tag, result.Repository, result.Files, result.Bytes, result.BundleSHA256)
}

func resolve3XUIBaseURL(value string) (string, error) {
	if value != "--auto" {
		return value, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	discovery, err := threexui.DiscoverLocal(ctx)
	if err != nil {
		return "", err
	}
	return discovery.BaseURL, nil
}

func read3XUIToken() (string, error) {
	if token := strings.TrimSpace(os.Getenv("ROUTEWEAVER_3XUI_TOKEN")); token != "" {
		return token, nil
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("3x-ui API token is required: set ROUTEWEAVER_3XUI_TOKEN or run this command interactively")
	}
	fmt.Fprint(os.Stderr, "3x-ui API token (input hidden): ")
	value, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", errors.New("could not read the 3x-ui API token securely")
	}
	token := strings.TrimSpace(string(value))
	if token == "" {
		return "", errors.New("3x-ui API token cannot be empty")
	}
	return token, nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage:")
	fmt.Fprintln(os.Stderr, "  routeweaver version")
	fmt.Fprintln(os.Stderr, "  routeweaver validate-config [path]")
	fmt.Fprintln(os.Stderr, "  routeweaver validate-sources [--publication] [path]")
	fmt.Fprintln(os.Stderr, "  routeweaver fetch-source <source-id> [sources.yaml] [data-root]")
	fmt.Fprintln(os.Stderr, "  routeweaver build [sources.yaml] [data-root] [policy.yaml]")
	fmt.Fprintln(os.Stderr, "  routeweaver update [sources.yaml] [data-root] [policy.yaml]")
	fmt.Fprintln(os.Stderr, "  routeweaver validate-lists [policy.yaml]")
	fmt.Fprintln(os.Stderr, "  routeweaver verify [data-root]")
	fmt.Fprintln(os.Stderr, "  routeweaver download-data [owner/repo] [data-root]")
	fmt.Fprintln(os.Stderr, "  routeweaver update-check [owner/repo]")
	fmt.Fprintln(os.Stderr, "  routeweaver self-update [owner/repo] (Linux/macOS/Windows; Windows uses a separate helper)")
	fmt.Fprintln(os.Stderr, "  routeweaver rollback-self-update (restores .previous backup; Windows uses a helper)")
	fmt.Fprintln(os.Stderr, "  routeweaver prepare-xray <data-root> <xray-config> <xray-binary> <empty-stage-dir>")
	fmt.Fprintln(os.Stderr, "  routeweaver activate-xray --confirm <active-dir> <stage-dir> <new-backup-dir> <xray-binary> <systemd-unit> [traffic-checks.json]")
	fmt.Fprintln(os.Stderr, "  routeweaver recover-xray --confirm <activation-parent-dir> <xray-binary> <systemd-unit> (rolls back interrupted activation unless completed version is healthy)")
	fmt.Fprintln(os.Stderr, "  routeweaver rollback-xray --confirm <active-dir> <backup-dir> <failed-dir> <xray-binary> <systemd-unit>")
	fmt.Fprintln(os.Stderr, "  routeweaver validate-3xui-preview <data-root> <preview.json> <xray-binary>")
	fmt.Fprintln(os.Stderr, "  routeweaver apply-3xui --confirm <panel-url|--auto> <data-root> <preview.json> <xray-binary> <new-backup.json> [route-checks.json]")
	fmt.Fprintln(os.Stderr, "  3x-ui URL policy: HTTPS for remote hosts; HTTP only for localhost/127.0.0.1/::1.")
	fmt.Fprintln(os.Stderr, "  routeweaver diagnose-3xui <panel-base-url|--auto> (read-only; token: ROUTEWEAVER_3XUI_TOKEN)")
	fmt.Fprintln(os.Stderr, "  routeweaver route-test-3xui <panel-base-url|--auto> <domain|ip> <destination> <expected-outbound-tag> [tcp|udp] [port]")
	fmt.Fprintln(os.Stderr, "  routeweaver probe-xray <loopback-socks5-address> <https-url> <expected-http-status> <expected-body-marker>")
	fmt.Fprintln(os.Stderr, "  routeweaver inspect-3xui <panel-base-url|--auto> (token: ROUTEWEAVER_3XUI_TOKEN)")
	fmt.Fprintln(os.Stderr, "  routeweaver setup-3xui (Linux; auto-discover and read-only inspect local 3x-ui; token: ROUTEWEAVER_3XUI_TOKEN)")
	fmt.Fprintln(os.Stderr, "  routeweaver plan-3xui <panel-base-url|--auto> <data-root> <new-preview.json> (read-only)")
	fmt.Fprintln(os.Stderr, "  routeweaver explain domain <name> [policy.yaml]")
	fmt.Fprintln(os.Stderr, "  routeweaver explain ip <address> [policy.yaml]")
}
