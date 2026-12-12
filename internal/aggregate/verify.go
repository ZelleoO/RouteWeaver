package aggregate

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// VerifyLatest validates the latest release pointer, every SHA256SUMS entry,
// the manifest digests, and the content-addressed bundle identity.
func VerifyLatest(root string) error {
	buildDir := filepath.Join(root, "build")
	if err := requireDirectory(buildDir); err != nil {
		return fmt.Errorf("build directory: %w", err)
	}
	if err := requireDirectory(filepath.Join(buildDir, "releases")); err != nil {
		return fmt.Errorf("releases directory: %w", err)
	}
	latestPath := filepath.Join(buildDir, "latest.json")
	if err := requireRegularFile(latestPath); err != nil {
		return fmt.Errorf("latest release pointer: %w", err)
	}
	if err := requireFileSize(latestPath, 1<<20); err != nil {
		return fmt.Errorf("latest release pointer: %w", err)
	}
	latestBytes, err := os.ReadFile(latestPath)
	if err != nil { return fmt.Errorf("read latest release pointer: %w", err) }
	var latest LatestArtifact
	if err := json.Unmarshal(latestBytes, &latest); err != nil { return fmt.Errorf("decode latest release pointer: %w", err) }
	if latest.SchemaVersion != "1.0" || len(latest.SHA256) != 64 {
		return fmt.Errorf("invalid latest release metadata")
	}
	if _, err := hex.DecodeString(latest.SHA256); err != nil { return fmt.Errorf("invalid latest bundle SHA-256: %w", err) }
	expectedDir := filepath.ToSlash(filepath.Join("releases", latest.SHA256))
	if latest.ReleaseDir != expectedDir { return fmt.Errorf("latest release path does not match its content hash") }
	releaseDir := filepath.Join(buildDir, filepath.FromSlash(latest.ReleaseDir))
	return verifyReleaseDirectory(releaseDir, latest)
}

// verifyReleaseDirectory validates a content-addressed bundle without relying on latest.json.
// The publisher uses it before atomically advancing the latest pointer.
func verifyReleaseDirectory(releaseDir string, latest LatestArtifact) error {
	if err := requireDirectory(releaseDir); err != nil {
		return fmt.Errorf("release directory: %w", err)
	}
	sumsPath := filepath.Join(releaseDir, "SHA256SUMS")
	if err := requireRegularFile(sumsPath); err != nil {
		return fmt.Errorf("release checksums: %w", err)
	}
	if err := requireFileSize(sumsPath, 1<<20); err != nil {
		return fmt.Errorf("release checksums: %w", err)
	}

	sumsFile, err := os.Open(sumsPath)
	if err != nil { return fmt.Errorf("open release checksums: %w", err) }
	defer sumsFile.Close()
	checked := make(map[string]bool)
	checkedHashes := make(map[string]string)
	scanner := bufio.NewScanner(sumsFile)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 || len(fields[0]) != 64 || filepath.Base(fields[1]) != fields[1] {
			return fmt.Errorf("invalid SHA256SUMS entry %q", scanner.Text())
		}
		if checked[fields[1]] { return fmt.Errorf("duplicate checksum entry for %q", fields[1]) }
		expected, err := hex.DecodeString(fields[0]); if err != nil { return fmt.Errorf("invalid checksum for %q", fields[1]) }
		filePath := filepath.Join(releaseDir, fields[1])
		if err := requireRegularFile(filePath); err != nil {
			return fmt.Errorf("release file %q: %w", fields[1], err)
		}
		if err := requireFileSize(filePath, maxVerifiedFileSize(fields[1])); err != nil {
			return fmt.Errorf("release file %q: %w", fields[1], err)
		}
		actualHex, err := hashFile(filePath)
		if err != nil { return fmt.Errorf("hash release file %q: %w", fields[1], err) }
		actual, err := hex.DecodeString(actualHex)
		if err != nil { return fmt.Errorf("encode actual checksum for %q: %w", fields[1], err) }
		if !equalBytes(expected, actual) { return fmt.Errorf("checksum mismatch for %q", fields[1]) }
		checked[fields[1]] = true
		checkedHashes[fields[1]] = actualHex
	}
	if err := scanner.Err(); err != nil { return fmt.Errorf("read SHA256SUMS: %w", err) }
	entries, err := os.ReadDir(releaseDir)
	if err != nil {
		return fmt.Errorf("list release directory: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == "SHA256SUMS" {
			continue
		}
		if !checked[name] {
			return fmt.Errorf("release contains unverified file %q", name)
		}
		if err := requireRegularFile(filepath.Join(releaseDir, name)); err != nil {
			return fmt.Errorf("release entry %q: %w", name, err)
		}
	}
	for _, required := range []string{"aggregation.json", "conflicts.json", "manifest.json"} {
		if !checked[required] { return fmt.Errorf("required file %q is not covered by SHA256SUMS", required) }
	}

	manifestPath := filepath.Join(releaseDir, "manifest.json")
	if err := requireFileSize(manifestPath, maxVerifiedFileSize("manifest.json")); err != nil {
		return fmt.Errorf("release manifest: %w", err)
	}
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil { return fmt.Errorf("read release manifest: %w", err) }
	var manifest ArtifactManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil { return fmt.Errorf("decode release manifest: %w", err) }
	if !manifest.CanPublish || manifest.BundleSHA256 != latest.SHA256 {
		return fmt.Errorf("manifest does not match latest release pointer")
	}
	if !checked["conflicts.json"] {
		return fmt.Errorf("required conflict report is not covered by SHA256SUMS")
	}

	routing := []byte(nil)
	if checked["xray-routing.json"] {
		routing, err = os.ReadFile(filepath.Join(releaseDir, "xray-routing.json"))
		if err != nil { return fmt.Errorf("read Xray routing for selector validation: %w", err) }
		if len(routing) > 0 {
			routingText := string(routing)
			if strings.Contains(routingText, "geosite:") && !checked["geosite.dat"] {
				return fmt.Errorf("Xray routing references GeoSite selectors but geosite.dat is missing")
			}
			if strings.Contains(routingText, "geoip:") && !checked["geoip.dat"] {
				return fmt.Errorf("Xray routing references GeoIP selectors but geoip.dat is missing")
			}
		}
	}
	bundleHasher := sha256.New()
	bundleFiles := []string{"aggregation.json", "xray-routing.json", "geosite.dat", "geoip.dat"}
	for i, name := range bundleFiles {
		if checked[name] {
			file, err := os.Open(filepath.Join(releaseDir, name))
			if err != nil { return fmt.Errorf("open %s for bundle hash: %w", name, err) }
			_, copyErr := io.Copy(bundleHasher, file)
			closeErr := file.Close()
			if copyErr != nil { return fmt.Errorf("hash %s in bundle: %w", name, copyErr) }
			if closeErr != nil { return fmt.Errorf("close %s after bundle hash: %w", name, closeErr) }
		}
		if i < len(bundleFiles)-1 {
			_, _ = bundleHasher.Write([]byte{0})
		}
	}
	if hex.EncodeToString(bundleHasher.Sum(nil)) != latest.SHA256 { return fmt.Errorf("release bundle content hash mismatch") }
	if checkedHashes["aggregation.json"] != manifest.SHA256 {
		return fmt.Errorf("aggregation digest does not match manifest")
	}
	if checkedHashes["conflicts.json"] != manifest.ConflictReportSHA256 {
		return fmt.Errorf("conflict report digest does not match manifest")
	}
	if checked["xray-routing.json"] != (manifest.XrayRoutingSHA256 != "") {
		return fmt.Errorf("Xray routing presence does not match manifest")
	}
	if checked["xray-routing.json"] && checkedHashes["xray-routing.json"] != manifest.XrayRoutingSHA256 {
		return fmt.Errorf("Xray routing digest does not match manifest")
	}
	if checked["geosite.dat"] != (manifest.GeoSiteSHA256 != "") || checked["geoip.dat"] != (manifest.GeoIPSHA256 != "") {
		return fmt.Errorf("GeoData presence does not match manifest")
	}
	if checked["geosite.dat"] && checkedHashes["geosite.dat"] != manifest.GeoSiteSHA256 {
		return fmt.Errorf("GeoSite digest does not match manifest")
	}
	if checked["geoip.dat"] && checkedHashes["geoip.dat"] != manifest.GeoIPSHA256 {
		return fmt.Errorf("GeoIP digest does not match manifest")
	}
	if checked["xray-routing.json"] {
		routingBytes, err := os.ReadFile(filepath.Join(releaseDir, "xray-routing.json"))
		if err != nil { return fmt.Errorf("read Xray routing for GeoData alias verification: %w", err) }
		siteAlias, err := extractResourceAlias(string(routingBytes), "geosite")
		if err != nil { return err }
		ipAlias, err := extractResourceAlias(string(routingBytes), "geoip")
		if err != nil { return err }
		if siteAlias != manifest.GeoSiteAlias || ipAlias != manifest.GeoIPAlias {
			return fmt.Errorf("release manifest GeoData aliases do not match Xray routing")
		}
	} else if manifest.GeoSiteAlias != "" || manifest.GeoIPAlias != "" {
		return fmt.Errorf("release manifest declares GeoData aliases without Xray routing")
	}
	return nil
}

func digestHex(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) { return false }
	var diff byte
	for i := range a { diff |= a[i] ^ b[i] }
	return diff == 0
}

func requireRegularFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%q is not a regular file (symlinks and special files are not allowed)", path)
	}
	return nil
}

func requireDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%q is not a real directory (symlinks are not allowed)", path)
	}
	return nil
}

func maxVerifiedFileSize(name string) int64 {
	switch name {
	case "aggregation.json":
		return 256 << 20
	case "xray-routing.json":
		return 64 << 20
	case "geosite.dat", "geoip.dat":
		return 512 << 20
	default:
		return 16 << 20
	}
}

func requireFileSize(path string, limit int64) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Size() > limit {
		return fmt.Errorf("file exceeds %d MiB size limit", limit>>20)
	}
	return nil
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil { return "", err }
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil { return "", err }
	return hex.EncodeToString(h.Sum(nil)), nil
}
