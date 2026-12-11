package releasefeed

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
)

const (
	apiBaseURL       = "https://api.github.com"
	maxAPIResponse   = 5 << 20
	maxAssetSize     = 128 << 20
	maxTotalSize     = 300 << 20
	maxRedirects     = 5
	maxReleasePages  = 100
)

var repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

var requiredAssets = []string{
	"aggregation.json",
	"conflicts.json",
	"manifest.json",
	"xray-routing.json",
	"SHA256SUMS",
}

var optionalAssets = []string{"geosite.dat", "geoip.dat"}

type Release struct {
	TagName    string        `json:"tag_name"`
	Draft      bool          `json:"draft"`
	Prerelease bool          `json:"prerelease"`
	Assets     []ReleaseAsset `json:"assets"`
}

type ReleaseAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type manifest struct {
	SchemaVersion  string `json:"schema_version"`
	CanPublish     bool   `json:"can_publish"`
	CanRedistribute bool   `json:"can_redistribute"`
	BundleSHA256   string `json:"bundle_sha256"`
	GeoSiteSHA256 string `json:"geosite_sha256"`
	GeoIPSHA256   string `json:"geoip_sha256"`
}

type Result struct {
	Repository  string
	Tag         string
	BundleSHA256 string
	Files       int
	Bytes       int64
}

// DownloadLatest fetches the newest published routing-data release, verifies
// every artifact and the content-addressed bundle, then atomically advances
// build/latest.json. Existing last-known-good data is not changed on failure.
func DownloadLatest(ctx context.Context, repository, root string) (Result, error) {
	return downloadLatest(ctx, repository, root, newHTTPClient())
}

func downloadLatest(ctx context.Context, repository, root string, client *http.Client) (Result, error) {
	if !repositoryPattern.MatchString(repository) {
		return Result{}, fmt.Errorf("repository must be in owner/name form")
	}
	parts := strings.Split(repository, "/")
	if parts[0] == "." || parts[0] == ".." || parts[1] == "." || parts[1] == ".." {
		return Result{}, fmt.Errorf("invalid repository name")
	}
	if client == nil {
		return Result{}, fmt.Errorf("HTTP client is required")
	}
	api, err := url.Parse(apiBaseURL + "/repos/" + parts[0] + "/" + parts[1] + "/releases")
	if err != nil || api.Scheme != "https" || api.Hostname() != "api.github.com" || api.User != nil {
		return Result{}, fmt.Errorf("invalid GitHub API URL")
	}
	var releases []Release
	for page := 1; page <= maxReleasePages; page++ {
		query := url.Values{"per_page": []string{"100"}, "page": []string{strconv.Itoa(page)}}
		pageURL := *api
		pageURL.RawQuery = query.Encode()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL.String(), nil)
		if err != nil {
			return Result{}, fmt.Errorf("create GitHub release request for page %d: %w", page, err)
		}
		request.Header.Set("Accept", "application/vnd.github+json")
		request.Header.Set("User-Agent", "RouteWeaver-DataUpdater/1.0")
		response, err := client.Do(request)
		if err != nil {
			return Result{}, fmt.Errorf("request GitHub releases page %d: %w", page, err)
		}
		if response.StatusCode != http.StatusOK {
			status := response.Status
			_ = response.Body.Close()
			return Result{}, fmt.Errorf("GitHub releases API page %d returned %s", page, status)
		}
		releaseBytes, readErr := io.ReadAll(io.LimitReader(response.Body, maxAPIResponse+1))
		closeErr := response.Body.Close()
		if readErr != nil {
			return Result{}, fmt.Errorf("read GitHub releases page %d: %w", page, readErr)
		}
		if closeErr != nil {
			return Result{}, fmt.Errorf("close GitHub releases page %d: %w", page, closeErr)
		}
		if int64(len(releaseBytes)) > maxAPIResponse {
			return Result{}, fmt.Errorf("GitHub releases page %d exceeds size limit", page)
		}
		var pageReleases []Release
		if err := json.Unmarshal(releaseBytes, &pageReleases); err != nil {
			return Result{}, fmt.Errorf("decode GitHub releases page %d: %w", page, err)
		}
		releases = append(releases, pageReleases...)
		if len(pageReleases) < 100 {
			break
		}
		if page == maxReleasePages {
			return Result{}, fmt.Errorf("GitHub releases pagination exceeded %d pages", maxReleasePages)
		}
	}
	selected, err := newestDataRelease(releases)
	if err != nil {
		return Result{}, err
	}
	assets, err := validateAssets(repository, selected)
	if err != nil {
		return Result{}, err
	}

	downloaded := make(map[string][]byte, len(assets))
	var total int64
	for _, name := range requiredAssets {
		asset := assets[name]
		data, err := downloadAsset(ctx, client, repository, asset)
		if err != nil {
			return Result{}, fmt.Errorf("download %s: %w", name, err)
		}
		total += int64(len(data))
		if total > maxTotalSize {
			return Result{}, fmt.Errorf("routing-data release exceeds total download limit")
		}
		downloaded[name] = data
	}

	var meta manifest
	if err := json.Unmarshal(downloaded["manifest.json"], &meta); err != nil {
		return Result{}, fmt.Errorf("decode routing-data manifest: %w", err)
	}
	if meta.SchemaVersion != "1.0" || !meta.CanPublish || !meta.CanRedistribute || len(meta.BundleSHA256) != 64 {
		return Result{}, fmt.Errorf("routing-data manifest is invalid or not publishable")
	}
	if _, err := hex.DecodeString(meta.BundleSHA256); err != nil {
		return Result{}, fmt.Errorf("manifest bundle hash is invalid: %w", err)
	}
	optionalHashes := map[string]string{
		"geosite.dat": meta.GeoSiteSHA256,
		"geoip.dat": meta.GeoIPSHA256,
	}
	for _, name := range optionalAssets {
		asset, exists := assets[name]
		digest := optionalHashes[name]
		if digest == "" && exists {
			return Result{}, fmt.Errorf("routing-data release contains %s but manifest does not declare it", name)
		}
		if digest != "" && !exists {
			return Result{}, fmt.Errorf("routing-data release is missing manifest-declared asset %s", name)
		}
		if !exists {
			continue
		}
		if len(digest) != 64 {
			return Result{}, fmt.Errorf("manifest contains an invalid %s digest", name)
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return Result{}, fmt.Errorf("manifest contains an invalid %s digest: %w", name, err)
		}
		data, err := downloadAsset(ctx, client, repository, asset)
		if err != nil {
			return Result{}, fmt.Errorf("download %s: %w", name, err)
		}
		total += int64(len(data))
		if total > maxTotalSize {
			return Result{}, fmt.Errorf("routing-data release exceeds total download limit")
		}
		downloaded[name] = data
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return Result{}, fmt.Errorf("resolve data root: %w", err)
	}
	if err := ensureRealDirectory(absRoot); err != nil {
		return Result{}, err
	}
	buildDir := filepath.Join(absRoot, "build")
	releasesDir := filepath.Join(buildDir, "releases")
	if err := ensureRealDirectory(buildDir); err != nil {
		return Result{}, err
	}
	if err := ensureRealDirectory(releasesDir); err != nil {
		return Result{}, err
	}

	finalReleaseDir := filepath.Join(releasesDir, meta.BundleSHA256)
	stageRoot, err := os.MkdirTemp(absRoot, ".routeweaver-download-*")
	if err != nil {
		return Result{}, fmt.Errorf("create download staging directory: %w", err)
	}
	defer os.RemoveAll(stageRoot)
	stageBuild := filepath.Join(stageRoot, "build")
	stageReleases := filepath.Join(stageBuild, "releases")
	stageRelease := filepath.Join(stageReleases, meta.BundleSHA256)
	if err := os.MkdirAll(stageRelease, 0o750); err != nil {
		return Result{}, fmt.Errorf("create staged release directory: %w", err)
	}
	for name, data := range downloaded {
		if err := writeNewFile(filepath.Join(stageRelease, name), data); err != nil {
			return Result{}, fmt.Errorf("write staged asset %s: %w", name, err)
		}
	}
	pointer := aggregate.LatestArtifact{
		SchemaVersion: "1.0",
		ReleaseDir: filepath.ToSlash(filepath.Join("releases", meta.BundleSHA256)),
		SHA256: meta.BundleSHA256,
	}
	pointerBytes, err := json.MarshalIndent(pointer, "", "  ")
	if err != nil {
		return Result{}, fmt.Errorf("encode latest data pointer: %w", err)
	}
	if err := writeNewFile(filepath.Join(stageBuild, "latest.json"), append(pointerBytes, '\n')); err != nil {
		return Result{}, fmt.Errorf("write staged latest pointer: %w", err)
	}
	if err := aggregate.VerifyLatest(stageRoot); err != nil {
		return Result{}, fmt.Errorf("downloaded routing-data bundle failed verification: %w", err)
	}

	if info, err := os.Lstat(finalReleaseDir); err == nil {
		// A previous run may have installed the immutable content-addressed
		// directory but failed before advancing latest.json. Reuse it only
		// when every expected file is a regular file with byte-identical
		// content and there are no unexpected entries.
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return Result{}, fmt.Errorf("existing content-addressed release path is not a real directory")
		}
		entries, readErr := os.ReadDir(finalReleaseDir)
		if readErr != nil {
			return Result{}, fmt.Errorf("inspect existing release directory: %w", readErr)
		}
		identical := len(entries) == len(downloaded)
		for _, entry := range entries {
			data, expected := downloaded[entry.Name()]
			if !expected || !entry.Type().IsRegular() {
				identical = false
				break
			}
			actual, readErr := os.ReadFile(filepath.Join(finalReleaseDir, entry.Name()))
			if readErr != nil || !bytes.Equal(actual, data) {
				identical = false
				break
			}
		}
		if !identical {
			return Result{}, fmt.Errorf("content-addressed release directory already exists with different or unverified contents; refusing to overwrite it")
		}
		if err := replaceAtomic(filepath.Join(buildDir, "latest.json"), append(pointerBytes, '\n')); err != nil {
			return Result{}, fmt.Errorf("advance latest routing-data pointer to verified existing release: %w", err)
		}
		return Result{Repository: repository, Tag: selected.TagName, BundleSHA256: meta.BundleSHA256, Files: len(downloaded), Bytes: total}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Result{}, fmt.Errorf("inspect existing release directory: %w", err)
	}

	if err := os.Rename(stageRelease, finalReleaseDir); err != nil {
		return Result{}, fmt.Errorf("publish verified routing-data directory: %w", err)
	}
	if err := replaceAtomic(filepath.Join(buildDir, "latest.json"), append(pointerBytes, '\n')); err != nil {
		return Result{}, fmt.Errorf("advance latest routing-data pointer: %w", err)
	}
	return Result{Repository: repository, Tag: selected.TagName, BundleSHA256: meta.BundleSHA256, Files: len(downloaded), Bytes: total}, nil
}

func newestDataRelease(releases []Release) (Release, error) {
	var selected Release
	var selectedRunID, selectedAttempt uint64
	found := false
	for _, candidate := range releases {
		if candidate.Draft || candidate.Prerelease || !strings.HasPrefix(candidate.TagName, "routing-data-") {
			continue
		}
		suffix := strings.TrimPrefix(candidate.TagName, "routing-data-")
		parts := strings.Split(suffix, "-")
		if len(parts) < 1 || len(parts) > 2 {
			continue
		}
		runID, err := strconv.ParseUint(parts[0], 10, 64)
		if err != nil {
			continue
		}
		// Older releases used routing-data-<run-number>. Treat them as
		// attempt 1 so existing published bundles remain discoverable.
		attempt := uint64(1)
		if len(parts) == 2 {
			attempt, err = strconv.ParseUint(parts[1], 10, 64)
			if err != nil || attempt == 0 {
				continue
			}
		}
		if !found || runID > selectedRunID || (runID == selectedRunID && attempt > selectedAttempt) {
			selected, selectedRunID, selectedAttempt, found = candidate, runID, attempt, true
		}
	}
	if !found {
		return Release{}, fmt.Errorf("no published routing-data release was found")
	}
	return selected, nil
}

func validateAssets(repository string, release Release) (map[string]ReleaseAsset, error) {
	expected := make(map[string]bool, len(requiredAssets)+len(optionalAssets))
	for _, name := range requiredAssets {
		expected[name] = true
	}
	for _, name := range optionalAssets {
		expected[name] = true
	}
	result := make(map[string]ReleaseAsset, len(expected))
	for _, asset := range release.Assets {
		if !expected[asset.Name] {
			return nil, fmt.Errorf("release contains unexpected asset %q", asset.Name)
		}
		if _, exists := result[asset.Name]; exists {
			return nil, fmt.Errorf("release contains duplicate asset %q", asset.Name)
		}
		if asset.Size < 1 || asset.Size > maxAssetSize {
			return nil, fmt.Errorf("asset %q has an invalid or excessive size", asset.Name)
		}
		parsed, err := url.ParseRequestURI(asset.BrowserDownloadURL)
		if err != nil || parsed.Scheme != "https" || parsed.Hostname() != "github.com" || parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" {
			return nil, fmt.Errorf("asset %q has an unsafe download URL", asset.Name)
		}
		expectedPath := "/" + repository + "/releases/download/" + release.TagName + "/" + asset.Name
		if parsed.EscapedPath() != expectedPath || (parsed.Port() != "" && parsed.Port() != "443") {
			return nil, fmt.Errorf("asset %q URL does not exactly match the selected GitHub release asset", asset.Name)
		}
		result[asset.Name] = asset
	}
	for _, name := range requiredAssets {
		if _, exists := result[name]; !exists {
			return nil, fmt.Errorf("release is missing required asset %q", name)
		}
	}
	return result, nil
}

func downloadAsset(ctx context.Context, client *http.Client, repository string, asset ReleaseAsset) ([]byte, error) {
	parsed, _ := url.Parse(asset.BrowserDownloadURL)
	if parsed.Scheme != "https" || parsed.Hostname() != "github.com" ||
		(parsed.Port() != "" && parsed.Port() != "443") ||
		!strings.HasPrefix(parsed.EscapedPath(), "/"+repository+"/releases/download/") {
		return nil, fmt.Errorf("asset URL is outside the expected GitHub repository")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("create asset request: %w", err)
	}
	request.Header.Set("User-Agent", "RouteWeaver-DataUpdater/1.0")
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("asset server returned %s", response.Status)
	}
	if response.ContentLength > maxAssetSize {
		return nil, fmt.Errorf("asset exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxAssetSize+1))
	if err != nil {
		return nil, fmt.Errorf("read asset: %w", err)
	}
	if int64(len(data)) > maxAssetSize || int64(len(data)) != asset.Size {
		return nil, fmt.Errorf("asset size mismatch or size limit exceeded")
	}
	return data, nil
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 2 * time.Minute,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return fmt.Errorf("GitHub download exceeded redirect limit")
			}
			host := strings.ToLower(request.URL.Hostname())
			switch host {
			case "github.com", "api.github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
			default:
				return fmt.Errorf("redirect to untrusted host %q was blocked", host)
			}
			if request.URL.Scheme != "https" || request.URL.User != nil ||
				request.URL.Fragment != "" || (request.URL.Port() != "" && request.URL.Port() != "443") {
				return fmt.Errorf("unsafe GitHub redirect URL")
			}
			return nil
		},
	}
}

func ensureRealDirectory(path string) error {
	if err := os.MkdirAll(path, 0o750); err != nil {
		return fmt.Errorf("create directory %s: %w", path, err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect directory %s: %w", path, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("path %s is not a real directory", path)
	}
	return nil
}

func writeNewFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func replaceAtomic(path string, data []byte) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("latest pointer is not a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".routeweaver-latest-*")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer os.Remove(temp)
	if err := file.Chmod(0o640); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(temp, path)
}
