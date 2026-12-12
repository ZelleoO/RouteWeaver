package aggregate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type ArtifactManifest struct {
	SchemaVersion         string         `json:"schema_version"`
	CanPublish            bool           `json:"can_publish"`
	CanRedistribute       bool           `json:"can_redistribute"`
	Sources               []SourceInfo   `json:"sources"`
	DomainCounts          map[string]int `json:"domain_counts"`
	PrefixCounts          map[string]int `json:"prefix_counts"`
	ConflictCount         int            `json:"conflict_count"`
	ResolvedConflictCount int            `json:"resolved_conflict_count"`
	SHA256                string         `json:"sha256,omitempty"`
	BundleSHA256          string         `json:"bundle_sha256,omitempty"`
	ConflictReportSHA256  string         `json:"conflict_report_sha256,omitempty"`
	XrayRoutingSHA256     string         `json:"xray_routing_sha256,omitempty"`
	GeoSiteSHA256         string         `json:"geosite_sha256,omitempty"`
	GeoIPSHA256           string         `json:"geoip_sha256,omitempty"`
	GeoSiteAlias          string         `json:"geosite_alias,omitempty"`
	GeoIPAlias            string         `json:"geoip_alias,omitempty"`
}

type LatestArtifact struct {
	SchemaVersion string `json:"schema_version"`
	ReleaseDir    string `json:"release_dir"`
	SHA256        string `json:"sha256"`
}

type WrittenArtifacts struct {
	ReportPath      string
	AggregationPath string
	ManifestPath    string
	XrayRoutingPath string
	ChecksumsPath   string
	GeoSitePath     string
	GeoIPPath       string
}

// WriteArtifacts writes aggregate data without an Xray routing fragment.
func WriteArtifacts(root string, result Result) (WrittenArtifacts, error) {
	return WriteArtifactsWithAssets(root, result, nil, nil, nil)
}

// WriteArtifactsWithXray writes a content-addressed release. Its identity
// includes both aggregate data and generated Xray routing bytes.
func WriteArtifactsWithXray(root string, result Result, xrayRouting []byte) (WrittenArtifacts, error) {
	return WriteArtifactsWithAssets(root, result, xrayRouting, nil, nil)
}

// WriteArtifactsWithAssets publishes routing JSON and optional Xray GeoData assets.
func WriteArtifactsWithAssets(root string, result Result, xrayRouting, geoSite, geoIP []byte) (WrittenArtifacts, error) {
	// GeoSite and GeoIP are independently optional. Each selector family
	// must have its matching asset, but a domain-only or IP-only deployment
	// must not need a fabricated empty companion file.
	if len(xrayRouting) > 0 {
		routingText := string(xrayRouting)
		if strings.Contains(routingText, "geosite:") && len(geoSite) == 0 {
			return WrittenArtifacts{}, fmt.Errorf("Xray routing references built-in GeoSite selectors but geosite.dat is missing")
		}
		if strings.Contains(routingText, "geoip:") && len(geoIP) == 0 {
			return WrittenArtifacts{}, fmt.Errorf("Xray routing references built-in GeoIP selectors but geoip.dat is missing")
		}
		siteAlias, err := extractResourceAlias(routingText, "geosite")
		if err != nil { return WrittenArtifacts{}, err }
		ipAlias, err := extractResourceAlias(routingText, "geoip")
		if err != nil { return WrittenArtifacts{}, err }
		if siteAlias != "" && len(geoSite) == 0 {
			return WrittenArtifacts{}, fmt.Errorf("Xray routing references custom GeoSite selectors but geosite.dat is missing")
		}
		if ipAlias != "" && len(geoIP) == 0 {
			return WrittenArtifacts{}, fmt.Errorf("Xray routing references custom GeoIP selectors but geoip.dat is missing")
		}
		if result.GeoSiteAlias != "" && result.GeoSiteAlias != siteAlias {
			return WrittenArtifacts{}, fmt.Errorf("aggregation GeoSite alias does not match Xray routing")
		}
		if result.GeoIPAlias != "" && result.GeoIPAlias != ipAlias {
			return WrittenArtifacts{}, fmt.Errorf("aggregation GeoIP alias does not match Xray routing")
		}
		result.GeoSiteAlias, result.GeoIPAlias = siteAlias, ipAlias
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		return WrittenArtifacts{}, fmt.Errorf("create artifact root: %w", err)
	}
	if err := requireDirectory(root); err != nil {
		return WrittenArtifacts{}, fmt.Errorf("artifact root: %w", err)
	}
	buildDir := filepath.Join(root, "build")
	releasesDir := filepath.Join(buildDir, "releases")
	for _, directory := range []string{buildDir, releasesDir} {
		if err := ensureRealDirectory(directory); err != nil {
			return WrittenArtifacts{}, fmt.Errorf("prepare artifact directory: %w", err)
		}
	}
	reportPath, err := WriteConflictReport(root, result)
	if err != nil {
		return WrittenArtifacts{}, err
	}
	written := WrittenArtifacts{ReportPath: reportPath}
	unresolvedConflicts := 0
	for _, conflict := range result.Conflicts {
		if !conflict.Resolved {
			unresolvedConflicts++
		}
	}
	if !result.CanPublish || unresolvedConflicts > 0 {
		return written, fmt.Errorf("aggregation has %d unresolved conflict(s); last-known-good output was preserved", unresolvedConflicts)
	}

	aggregation, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return written, fmt.Errorf("encode aggregation: %w", err)
	}
	report, err := json.MarshalIndent(result.Conflicts, "", "  ")
	if err != nil {
		return written, fmt.Errorf("encode conflict report: %w", err)
	}
	aggregationFile := append(append([]byte(nil), aggregation...), '\n')
	reportFile := append(append([]byte(nil), report...), '\n')
	aggregationDigest := sha256.Sum256(aggregationFile)
	aggregationHash := hex.EncodeToString(aggregationDigest[:])
	reportDigest := sha256.Sum256(reportFile)
	reportHash := hex.EncodeToString(reportDigest[:])

	bundleHasher := sha256.New()
	_, _ = bundleHasher.Write(aggregationFile)
	_, _ = bundleHasher.Write([]byte{0})
	_, _ = bundleHasher.Write(xrayRouting)
	_, _ = bundleHasher.Write([]byte{0})
	_, _ = bundleHasher.Write(geoSite)
	_, _ = bundleHasher.Write([]byte{0})
	_, _ = bundleHasher.Write(geoIP)
	bundleHash := hex.EncodeToString(bundleHasher.Sum(nil))
	releaseDir := filepath.Join(releasesDir, bundleHash)
	if err := ensureRealDirectory(releaseDir); err != nil {
		return written, fmt.Errorf("prepare versioned release directory: %w", err)
	}

	xrayHash := ""
	xrayPath := ""
	if len(xrayRouting) > 0 {
		sum := sha256.Sum256(xrayRouting)
		xrayHash = hex.EncodeToString(sum[:])
		xrayPath = filepath.Join(releaseDir, "xray-routing.json")
		if err := replaceAtomic(xrayPath, xrayRouting, 0o640); err != nil {
			return written, err
		}
	}
	geoSiteHash, geoIPHash := "", ""
	if len(geoSite) > 0 { sum := sha256.Sum256(geoSite); geoSiteHash = hex.EncodeToString(sum[:]) }
	if len(geoIP) > 0 { sum := sha256.Sum256(geoIP); geoIPHash = hex.EncodeToString(sum[:]) }
	manifest := ArtifactManifest{
		SchemaVersion: "1.0", CanPublish: true, CanRedistribute: result.CanRedistribute, Sources: result.Sources,
		DomainCounts: make(map[string]int), PrefixCounts: make(map[string]int),
		ConflictCount: unresolvedConflicts, ResolvedConflictCount: len(result.Conflicts) - unresolvedConflicts,
		SHA256: aggregationHash, BundleSHA256: bundleHash,
		ConflictReportSHA256: reportHash, XrayRoutingSHA256: xrayHash, GeoSiteSHA256: geoSiteHash, GeoIPSHA256: geoIPHash,
		GeoSiteAlias: result.GeoSiteAlias, GeoIPAlias: result.GeoIPAlias,
	}
	for category, values := range result.Domains {
		manifest.DomainCounts[category] = len(values)
	}
	for category, values := range result.Prefixes {
		manifest.PrefixCounts[category] = len(values)
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return written, fmt.Errorf("encode aggregation manifest: %w", err)
	}
	manifestFile := append(append([]byte(nil), manifestBytes...), '\n')
	aggregationPath := filepath.Join(releaseDir, "aggregation.json")
	manifestPath := filepath.Join(releaseDir, "manifest.json")
	conflictReleasePath := filepath.Join(releaseDir, "conflicts.json")
	if err := replaceAtomic(aggregationPath, aggregationFile, 0o640); err != nil {
		return written, err
	}
	if err := replaceAtomic(manifestPath, manifestFile, 0o640); err != nil {
		return written, err
	}
	if err := replaceAtomic(conflictReleasePath, reportFile, 0o640); err != nil {
		return written, err
	}

	checksumFiles := map[string][]byte{
		"aggregation.json": aggregationFile,
		"conflicts.json": reportFile,
		"manifest.json": manifestFile,
	}
	if len(xrayRouting) > 0 {
		checksumFiles["xray-routing.json"] = xrayRouting
	}
	if len(geoSite) > 0 {
		if err := replaceAtomic(filepath.Join(releaseDir, "geosite.dat"), geoSite, 0o640); err != nil { return written, err }
		checksumFiles["geosite.dat"] = geoSite
		written.GeoSitePath = filepath.Join(releaseDir, "geosite.dat")
	}
	if len(geoIP) > 0 {
		if err := replaceAtomic(filepath.Join(releaseDir, "geoip.dat"), geoIP, 0o640); err != nil { return written, err }
		checksumFiles["geoip.dat"] = geoIP
		written.GeoIPPath = filepath.Join(releaseDir, "geoip.dat")
	}
	names := make([]string, 0, len(checksumFiles))
	for name := range checksumFiles {
		names = append(names, name)
	}
	sort.Strings(names)
	var sums strings.Builder
	for _, name := range names {
		sum := sha256.Sum256(checksumFiles[name])
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	checksumsPath := filepath.Join(releaseDir, "SHA256SUMS")
	if err := replaceAtomic(checksumsPath, []byte(sums.String()), 0o640); err != nil {
		return written, err
	}

	latest := LatestArtifact{
		SchemaVersion: "1.0",
		ReleaseDir: filepath.ToSlash(filepath.Join("releases", bundleHash)),
		SHA256: bundleHash,
	}
	if err := verifyReleaseDirectory(releaseDir, latest); err != nil {
		return written, fmt.Errorf("verify generated release before publication: %w", err)
	}
	latestBytes, err := json.MarshalIndent(latest, "", "  ")
	if err != nil {
		return written, fmt.Errorf("encode latest artifact pointer: %w", err)
	}
	if err := replaceAtomic(filepath.Join(buildDir, "latest.json"), append(latestBytes, '\n'), 0o640); err != nil {
		return written, err
	}
	written.AggregationPath = aggregationPath
	written.ManifestPath = manifestPath
	written.XrayRoutingPath = xrayPath
	written.ChecksumsPath = checksumsPath
	return written, nil
}


func ensureRealDirectory(path string) error {
	info, err := os.Lstat(path)
	if err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%q is not a real directory (symlinks are not allowed)", path)
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	if err := os.Mkdir(path, 0o750); err != nil {
		if os.IsExist(err) {
			return requireDirectory(path)
		}
		return err
	}
	return requireDirectory(path)
}

func WriteConflictReport(root string, result Result) (string, error) {
	buildDir := filepath.Join(root, "build")
	if err := os.MkdirAll(buildDir, 0o750); err != nil {
		return "", fmt.Errorf("create build directory: %w", err)
	}
	report, err := json.MarshalIndent(result.Conflicts, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode conflict report: %w", err)
	}
	path := filepath.Join(buildDir, "conflicts.json")
	if err := replaceAtomic(path, append(report, '\n'), 0o640); err != nil {
		return "", err
	}
	return path, nil
}

func replaceAtomic(path string, data []byte, mode os.FileMode) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".routeweaver-build-*")
	if err != nil {
		return fmt.Errorf("create temporary build artifact: %w", err)
	}
	temp := file.Name()
	defer os.Remove(temp)
	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		return fmt.Errorf("set build artifact permissions: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("write build artifact: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync build artifact: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close build artifact: %w", err)
	}
	if err := os.Rename(temp, path); err != nil {
		return fmt.Errorf("publish build artifact: %w", err)
	}
	return nil
}


// extractResourceAlias finds the single content-addressed Xray ext resource alias
// referenced for a GeoSite or GeoIP file. Multiple aliases are rejected because
// one RouteWeaver bundle contains one resource file of each kind.
func extractResourceAlias(routingText, kind string) (string, error) {
	marker := "ext:" + kind + "_"
	alias := ""
	remaining := routingText
	for {
		index := strings.Index(remaining, marker)
		if index < 0 { break }
		remaining = remaining[index+len(marker):]
		end := strings.IndexByte(remaining, ':')
		if end < 0 { return "", fmt.Errorf("malformed Xray external %s selector", kind) }
		filename := remaining[:end]
		if !strings.HasSuffix(filename, ".dat") { return "", fmt.Errorf("invalid Xray external %s filename %q", kind, filename) }
		candidate := strings.TrimSuffix(filename, ".dat")
		const prefix = "routeweaver_"
		if !strings.HasPrefix(candidate, prefix) || len(candidate) != len(prefix)+16 {
			return "", fmt.Errorf("invalid RouteWeaver %s resource alias %q", kind, candidate)
		}
		if _, err := hex.DecodeString(strings.TrimPrefix(candidate, prefix)); err != nil {
			return "", fmt.Errorf("invalid RouteWeaver %s resource alias %q", kind, candidate)
		}
		if alias != "" && alias != candidate { return "", fmt.Errorf("Xray routing references multiple RouteWeaver %s resources", kind) }
		alias = candidate
	}
	return alias, nil
}
