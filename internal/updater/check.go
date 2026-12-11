package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	apiBase = "https://api.github.com"
	maxReleaseResponse = 5 << 20
	maxReleaseAssetSize = 128 << 20
)

var (
	repositoryRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	versionRE = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z.-]+))?(?:\+([0-9A-Za-z.-]+))?$`)
)

type Release struct {
	TagName string `json:"tag_name"`
	Draft bool `json:"draft"`
	Prerelease bool `json:"prerelease"`
	Assets []Asset `json:"assets"`
}

type Asset struct {
	Name string `json:"name"`
	Size int64 `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type Result struct {
	Repository string
	CurrentVersion string
	LatestVersion string
	UpdateAvailable bool
	AssetName string
	AssetURL string
	AssetSize int64
	ChecksumsSize int64
	ChecksumsName string
	ChecksumsURL string
}

type parsedVersion struct {
	major, minor, patch uint64
	prerelease []string
}

// Check queries the repository's latest stable GitHub Release and verifies
// that it contains the archive and checksum manifest for the current platform.
// It does not download, install, or execute any release asset.
func Check(ctx context.Context, repository, currentVersion, goos, goarch string) (Result, error) {
	return check(ctx, repository, currentVersion, goos, goarch, newHTTPClient())
}

// checkTag selects one exact, published prerelease tag. It is used by the
// explicit prerelease acceptance path; normal self-update remains stable-only.
func checkTag(ctx context.Context, repository, tag, currentVersion, goos, goarch string, client *http.Client) (Result, error) {
	if _, err := parseVersion(tag); err != nil {
		return Result{}, fmt.Errorf("release tag is not a supported semantic version: %w", err)
	}
	return checkRelease(ctx, repository, currentVersion, goos, goarch, "tags/"+url.PathEscape(tag), tag, true, client)
}

func check(ctx context.Context, repository, currentVersion, goos, goarch string, client *http.Client) (Result, error) {
	return checkRelease(ctx, repository, currentVersion, goos, goarch, "latest", "", false, client)
}

func checkRelease(ctx context.Context, repository, currentVersion, goos, goarch, releaseEndpoint, expectedTag string, expectedPrerelease bool, client *http.Client) (Result, error) {
	if !repositoryRE.MatchString(repository) {
		return Result{}, fmt.Errorf("repository must be in owner/name form")
	}
	parts := strings.Split(repository, "/")
	if parts[0] == "." || parts[0] == ".." || parts[1] == "." || parts[1] == ".." {
		return Result{}, fmt.Errorf("invalid repository name")
	}
	if client == nil {
		return Result{}, fmt.Errorf("HTTP client is required")
	}
	current, err := parseVersion(currentVersion)
	if err != nil {
		return Result{}, fmt.Errorf("current RouteWeaver version is invalid: %w", err)
	}
	if goos == "" || goarch == "" || strings.ContainsAny(goos+goarch, `/\\\\`) {
		return Result{}, fmt.Errorf("operating system and architecture are required")
	}
	ext := "tar.gz"
	if goos == "windows" {
		ext = "zip"
	}
	endpoint := apiBase + "/repos/" + parts[0] + "/" + parts[1] + "/releases/" + releaseEndpoint
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Result{}, fmt.Errorf("create latest release request: %w", err)
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "RouteWeaver-Updater/1.0")
	response, err := client.Do(request)
	if err != nil {
		return Result{}, fmt.Errorf("request latest RouteWeaver release: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("GitHub latest release API returned %s", response.Status)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxReleaseResponse+1))
	if err != nil {
		return Result{}, fmt.Errorf("read latest release response: %w", err)
	}
	if len(data) > maxReleaseResponse {
		return Result{}, fmt.Errorf("latest release response exceeds size limit")
	}
	var release Release
	if err := json.Unmarshal(data, &release); err != nil {
		return Result{}, fmt.Errorf("decode latest release response: %w", err)
	}
	if release.Draft || release.Prerelease != expectedPrerelease {
		return Result{}, fmt.Errorf("GitHub release endpoint returned a draft or a release with an unexpected prerelease status")
	}
	if expectedTag != "" && release.TagName != expectedTag {
		return Result{}, fmt.Errorf("GitHub release tag %q does not match requested tag %q", release.TagName, expectedTag)
	}
	latest, err := parseVersion(release.TagName)
	if err != nil {
		return Result{}, fmt.Errorf("latest release tag %q is not a supported semantic version: %w", release.TagName, err)
	}
	assetName := fmt.Sprintf("routeweaver-%s-%s-%s.%s", release.TagName, goos, goarch, ext)
	var archive, checksums *Asset
	for i := range release.Assets {
		asset := &release.Assets[i]
		if asset.Name == assetName {
			archive = asset
		}
		if asset.Name == "SHA256SUMS" {
			checksums = asset
		}
	}
	if archive == nil || checksums == nil {
		return Result{}, fmt.Errorf("latest release has no release archive for %s/%s or no SHA256SUMS asset", goos, goarch)
	}
	archiveURL, err := validateAssetURL(repository, release.TagName, *archive)
	if err != nil {
		return Result{}, fmt.Errorf("validate platform archive: %w", err)
	}
	checksumURL, err := validateAssetURL(repository, release.TagName, *checksums)
	if err != nil {
		return Result{}, fmt.Errorf("validate checksum manifest: %w", err)
	}
	if archive.Size < 1 || archive.Size > maxReleaseAssetSize || checksums.Size < 1 || checksums.Size > 1<<20 {
		return Result{}, fmt.Errorf("latest release assets have invalid or excessive sizes")
	}
	return Result{
		Repository: repository, CurrentVersion: currentVersion, LatestVersion: release.TagName,
		UpdateAvailable: compareVersions(latest, current) > 0,
		AssetName: assetName, AssetURL: archiveURL, AssetSize: archive.Size,
		ChecksumsName: checksums.Name, ChecksumsURL: checksumURL, ChecksumsSize: checksums.Size,
	}, nil
}

func validateAssetURL(repository, tag string, asset Asset) (string, error) {
	parsed, err := url.ParseRequestURI(asset.BrowserDownloadURL)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() != "github.com" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		(parsed.Port() != "" && parsed.Port() != "443") {
		return "", fmt.Errorf("asset %q has an unsafe download URL", asset.Name)
	}
	expected := "/" + repository + "/releases/download/" + tag + "/" + asset.Name
	if parsed.EscapedPath() != expected {
		return "", fmt.Errorf("asset %q URL does not match the selected release", asset.Name)
	}
	return parsed.String(), nil
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 2 * time.Minute,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) > 5 {
				return fmt.Errorf("GitHub API exceeded redirect limit")
			}
			if request.URL.Scheme != "https" || request.URL.User != nil ||
				(request.URL.Port() != "" && request.URL.Port() != "443") {
				return fmt.Errorf("unsafe redirect URL")
			}
			switch strings.ToLower(request.URL.Hostname()) {
			case "api.github.com", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
				return nil
			default:
				return fmt.Errorf("redirect to untrusted host %q was blocked", request.URL.Hostname())
			}
		},
	}
}

func parseVersion(value string) (parsedVersion, error) {
	match := versionRE.FindStringSubmatch(strings.TrimSpace(value))
	if match == nil {
		return parsedVersion{}, fmt.Errorf("expected semantic version MAJOR.MINOR.PATCH")
	}
	major, err := strconv.ParseUint(match[1], 10, 64)
	if err != nil { return parsedVersion{}, err }
	minor, err := strconv.ParseUint(match[2], 10, 64)
	if err != nil { return parsedVersion{}, err }
	patch, err := strconv.ParseUint(match[3], 10, 64)
	if err != nil { return parsedVersion{}, err }
	result := parsedVersion{major:major,minor:minor,patch:patch}
	if match[4] != "" {
		result.prerelease = strings.Split(match[4], ".")
		if err := validateVersionIdentifiers(result.prerelease, true); err != nil {
			return parsedVersion{}, fmt.Errorf("invalid prerelease: %w", err)
		}
	}
	if match[5] != "" {
		if err := validateVersionIdentifiers(strings.Split(match[5], "."), false); err != nil {
			return parsedVersion{}, fmt.Errorf("invalid build metadata: %w", err)
		}
	}
	return result,nil
}

func validateVersionIdentifiers(identifiers []string, prerelease bool) error {
	for _, identifier := range identifiers {
		if identifier == "" {
			return fmt.Errorf("empty identifier")
		}
		numeric := true
		for _, character := range identifier {
			if character < '0' || character > '9' {
				numeric = false
				break
			}
		}
		if prerelease && numeric && len(identifier) > 1 && identifier[0] == '0' {
			return fmt.Errorf("numeric prerelease identifier %q has a leading zero", identifier)
		}
	}
	return nil
}

// compareVersions follows SemVer precedence for the fields accepted above.
func compareVersions(a,b parsedVersion) int {
	if a.major != b.major { if a.major>b.major { return 1 }; return -1 }
	if a.minor != b.minor { if a.minor>b.minor { return 1 }; return -1 }
	if a.patch != b.patch { if a.patch>b.patch { return 1 }; return -1 }
	if len(a.prerelease)==0 && len(b.prerelease)>0 { return 1 }
	if len(a.prerelease)>0 && len(b.prerelease)==0 { return -1 }
	for i:=0;i<len(a.prerelease)&&i<len(b.prerelease);i++ {
		x,y:=a.prerelease[i],b.prerelease[i]
		xNumeric,yNumeric:=isNumericIdentifier(x),isNumericIdentifier(y)
		switch {
		case xNumeric && yNumeric:
			if len(x)>len(y) { return 1 }
			if len(x)<len(y) { return -1 }
			if x>y { return 1 }
			if x<y { return -1 }
		case xNumeric && !yNumeric:
			return -1
		case !xNumeric && yNumeric:
			return 1
		default:
			if x>y { return 1 }
			if x<y { return -1 }
		}
	}
	if len(a.prerelease)>len(b.prerelease) { return 1 }
	if len(a.prerelease)<len(b.prerelease) { return -1 }
	return 0
}

func isNumericIdentifier(value string) bool {
	if value == "" { return false }
	for _, character := range value {
		if character < '0' || character > '9' { return false }
	}
	return true
}
