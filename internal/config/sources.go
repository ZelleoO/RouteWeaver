package config

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

var validSourceID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$")

type SourceFile struct {
	SchemaVersion string         `yaml:"schema_version"`
	Settings      SourceSettings `yaml:"settings"`
	Sources       []Source       `yaml:"sources"`
}

type SourceSettings struct {
	FetchTimeout       string `yaml:"fetch_timeout"`
	MaxDownloadSizeMB  int    `yaml:"max_download_size_mb"`
	VerifyTLS          bool   `yaml:"verify_tls"`
	RetainRawSnapshots bool   `yaml:"retain_raw_snapshots"`
}

type Source struct {
	ID             string        `yaml:"id"`
	Name           string        `yaml:"name"`
	Enabled        bool          `yaml:"enabled"`
	URL            string        `yaml:"url"`
	Format         string        `yaml:"format"`
	Category       string        `yaml:"category"`
	UpdateInterval string        `yaml:"update_interval"`
	OnError        string        `yaml:"on_error"`
	MinEntries     int           `yaml:"min_entries"`
	MaxChangePercent float64     `yaml:"max_change_percent"`
	InvalidEntriesPolicy string  `yaml:"invalid_entries"`
	MaxInvalidEntries int        `yaml:"max_invalid_entries"`
	MaxInvalidPercent float64    `yaml:"max_invalid_percent"`
	License        SourceLicense `yaml:"license"`
	Signature      *SourceSignature `yaml:"signature,omitempty"`
}

type SourceSignature struct {
	Type               string `yaml:"type"`
	PublicKey          string `yaml:"public_key"`
	MaxAge             string `yaml:"max_age"`
	RollbackProtection bool   `yaml:"rollback_protection"`
}

type SourceLicense struct {
	Name                  string                 `yaml:"name"`
	URL                   string                 `yaml:"url"`
	LocalUseAllowed       bool                   `yaml:"local_use_allowed"`
	LocalUseEvidence      *SourceLicenseEvidence `yaml:"local_use_evidence"`
	RedistributionAllowed bool                   `yaml:"redistribution_allowed"`
	CommercialUseAllowed  *bool                  `yaml:"commercial_use_allowed"`
	ShareAlike            *bool                  `yaml:"share_alike"`
	Evidence              *SourceLicenseEvidence `yaml:"evidence"`
	AttributionRequired   bool                   `yaml:"attribution_required"`
	Attribution           string                 `yaml:"attribution"`
}

type SourceLicenseEvidence struct {
	Type       string `yaml:"type"`
	URL        string `yaml:"url"`
	Scope      string `yaml:"scope"`
	ReviewedAt string `yaml:"reviewed_at"`
}

func LoadSourceFile(path string) (SourceFile, error) {
	file, err := os.Open(path)
	if err != nil {
		return SourceFile{}, fmt.Errorf("open sources config: %w", err)
	}
	defer file.Close()
	return DecodeSourceFile(file)
}

func DecodeSourceFile(reader io.Reader) (SourceFile, error) {
	decoder := yaml.NewDecoder(reader)
	decoder.KnownFields(true)
	var result SourceFile
	if err := decoder.Decode(&result); err != nil {
		return SourceFile{}, fmt.Errorf("decode sources YAML: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return SourceFile{}, fmt.Errorf("sources YAML must contain exactly one document")
		}
		return SourceFile{}, fmt.Errorf("read trailing sources YAML: %w", err)
	}
	if err := result.Validate(); err != nil {
		return SourceFile{}, err
	}
	return result, nil
}

func (f SourceFile) Validate() error {
	if f.SchemaVersion != "1.0" {
		return fmt.Errorf("unsupported sources schema_version %q; expected 1.0", f.SchemaVersion)
	}
	timeout, err := time.ParseDuration(f.Settings.FetchTimeout)
	if err != nil || timeout <= 0 {
		return fmt.Errorf("settings.fetch_timeout must be a positive Go duration")
	}
	if f.Settings.MaxDownloadSizeMB < 1 || f.Settings.MaxDownloadSizeMB > 100 {
		return fmt.Errorf("settings.max_download_size_mb must be between 1 and 100")
	}
	if !f.Settings.VerifyTLS {
		return fmt.Errorf("settings.verify_tls must be true")
	}
	if !f.Settings.RetainRawSnapshots {
		return fmt.Errorf("settings.retain_raw_snapshots must be true in v1")
	}

	seen := make(map[string]struct{}, len(f.Sources))
	for i, source := range f.Sources {
		prefix := fmt.Sprintf("sources[%d]", i)
		if !validSourceID.MatchString(source.ID) || strings.Contains(source.ID, "..") || strings.TrimSpace(source.Name) == "" {
			return fmt.Errorf("%s: id must be a safe identifier and name is required", prefix)
		}
		if _, exists := seen[source.ID]; exists {
			return fmt.Errorf("%s: duplicate source id %q", prefix, source.ID)
		}
		seen[source.ID] = struct{}{}

		parsedURL, err := url.ParseRequestURI(source.URL)
		if err != nil || parsedURL.Scheme != "https" || parsedURL.Hostname() == "" || parsedURL.User != nil || parsedURL.Fragment != "" || hasSensitiveURLQuery(parsedURL) {
			return fmt.Errorf("%s: URL must be a valid HTTPS URL without user info or fragments", prefix)
		}
		if address, parseErr := netip.ParseAddr(parsedURL.Hostname()); parseErr == nil {
			if !address.IsGlobalUnicast() || address.IsPrivate() || address.IsLoopback() ||
				address.IsLinkLocalUnicast() || address.IsMulticast() || address.IsUnspecified() {
				return fmt.Errorf("%s: URL must not target a non-public IP address", prefix)
			}
		}
		if source.Format != "domain-list" && source.Format != "ip-list" && source.Format != "mixed-list" {
			return fmt.Errorf("%s: unsupported format %q", prefix, source.Format)
		}
		switch source.Category {
		case "blocked-domains", "blocked-ipv4", "blocked-ipv6", "force-vpn", "force-direct", "blocked":
		default:
			return fmt.Errorf("%s: unsupported category %q", prefix, source.Category)
		}
		interval, err := time.ParseDuration(source.UpdateInterval)
		if err != nil || interval < time.Hour {
			return fmt.Errorf("%s: update_interval must be at least 1h", prefix)
		}
		if source.OnError != "keep_previous" && source.OnError != "fail" {
			return fmt.Errorf("%s: on_error must be keep_previous or fail", prefix)
		}
		if source.MinEntries < 0 || source.MinEntries > 10000000 {
			return fmt.Errorf("%s: min_entries must be between 0 and 10000000", prefix)
		}
		if source.MaxChangePercent < 0 || source.MaxChangePercent > 1000 {
			return fmt.Errorf("%s: max_change_percent must be between 0 and 1000 (0 disables change detection)", prefix)
		}
		invalidPolicy := source.InvalidEntriesPolicy
		if invalidPolicy == "" {
			invalidPolicy = "reject"
		}
		if invalidPolicy != "reject" && invalidPolicy != "skip" {
			return fmt.Errorf("%s: invalid_entries must be reject or skip", prefix)
		}
		if source.MaxInvalidEntries < 0 || source.MaxInvalidEntries > 100000 {
			return fmt.Errorf("%s: max_invalid_entries must be between 0 and 100000", prefix)
		}
		if source.MaxInvalidPercent < 0 || source.MaxInvalidPercent > 1 {
			return fmt.Errorf("%s: max_invalid_percent must be between 0 and 1", prefix)
		}
		if invalidPolicy == "skip" {
			if source.Format != "domain-list" {
				return fmt.Errorf("%s: invalid_entries: skip is currently supported only for domain-list", prefix)
			}
			if source.MaxInvalidEntries < 1 || source.MaxInvalidPercent <= 0 {
				return fmt.Errorf("%s: skip policy requires max_invalid_entries > 0 and max_invalid_percent in (0, 1]", prefix)
			}
		} else if source.MaxInvalidEntries != 0 || source.MaxInvalidPercent != 0 {
			return fmt.Errorf("%s: invalid-entry limits require invalid_entries: skip", prefix)
		}
		if source.Signature != nil {
			signature := source.Signature
			if signature.Type != "ed25519-snyfer-exact-list" {
				return fmt.Errorf("%s: unsupported signature.type %q", prefix, signature.Type)
			}
			if source.Format != "domain-list" || source.Category != "blocked-domains" {
				return fmt.Errorf("%s: ed25519-snyfer-exact-list requires domain-list / blocked-domains", prefix)
			}
			key, err := base64.StdEncoding.DecodeString(signature.PublicKey)
			if err != nil || len(key) != 32 {
				return fmt.Errorf("%s: signature.public_key must be a base64-encoded 32-byte Ed25519 public key", prefix)
			}
			maxAge, err := time.ParseDuration(signature.MaxAge)
			if err != nil || maxAge <= 0 || maxAge > 30*24*time.Hour {
				return fmt.Errorf("%s: signature.max_age must be a positive duration no greater than 720h", prefix)
			}
			if !signature.RollbackProtection {
				return fmt.Errorf("%s: signature.rollback_protection must be true", prefix)
			}
		}
		if strings.TrimSpace(source.License.Name) == "" {
			return fmt.Errorf("%s: license.name is required", prefix)
		}
		if source.License.URL != "" {
			licenseURL, err := url.ParseRequestURI(source.License.URL)
			if err != nil || (licenseURL.Scheme != "https" && licenseURL.Scheme != "http") || licenseURL.Hostname() == "" || licenseURL.User != nil || licenseURL.Fragment != "" || hasSensitiveURLQuery(licenseURL) {
				return fmt.Errorf("%s: license.url must be a valid HTTP(S) URL", prefix)
			}
		}
		if source.License.RedistributionAllowed {
			if source.License.Evidence == nil {
				return fmt.Errorf("%s: redistribution_allowed requires license.evidence proving rights to the feed data", prefix)
			}
			evidence := source.License.Evidence
			switch evidence.Type {
			case "explicit-data-license", "written-permission", "public-domain", "government-open-data":
			default:
				return fmt.Errorf("%s: license.evidence.type must identify explicit-data-license, written-permission, public-domain or government-open-data", prefix)
			}
			if evidence.Scope != "feed-data" {
				return fmt.Errorf("%s: license.evidence.scope must be feed-data; repository-code evidence is insufficient", prefix)
			}
			evidenceURL, err := url.ParseRequestURI(evidence.URL)
			if err != nil || evidenceURL.Scheme != "https" || evidenceURL.Hostname() == "" || evidenceURL.User != nil || evidenceURL.Fragment != "" || hasSensitiveURLQuery(evidenceURL) {
				return fmt.Errorf("%s: license.evidence.url must be a valid HTTPS URL without credentials or fragments", prefix)
			}
			if _, err := time.Parse("2006-01-02", evidence.ReviewedAt); err != nil {
				return fmt.Errorf("%s: license.evidence.reviewed_at must use YYYY-MM-DD", prefix)
			}
			if evidence.Type == "explicit-data-license" {
				licenseURL, err := url.ParseRequestURI(source.License.URL)
				if err != nil || licenseURL.Scheme != "https" || licenseURL.Hostname() == "" || licenseURL.User != nil || licenseURL.Fragment != "" {
					return fmt.Errorf("%s: explicit-data-license evidence requires a valid HTTPS license.url", prefix)
				}
			}
		}
		if source.Enabled && !source.License.RedistributionAllowed {
			if !source.License.LocalUseAllowed {
				return fmt.Errorf("%s: enabled local-only source must explicitly allow local use", prefix)
			}
			evidence := source.License.LocalUseEvidence
			if evidence == nil {
				return fmt.Errorf("%s: local_use_allowed requires local_use_evidence", prefix)
			}
			if evidence.Type != "explicit-data-license" && evidence.Type != "written-permission" && evidence.Type != "public-domain" && evidence.Type != "government-open-data" {
				return fmt.Errorf("%s: local_use_evidence.type must identify explicit-data-license, written-permission, public-domain or government-open-data", prefix)
			}
			if evidence.Scope != "feed-data-local-use" {
				return fmt.Errorf("%s: local_use_evidence.scope must be feed-data-local-use", prefix)
			}
			evidenceURL, err := url.ParseRequestURI(evidence.URL)
			if err != nil || evidenceURL.Scheme != "https" || evidenceURL.Hostname() == "" || evidenceURL.User != nil || evidenceURL.Fragment != "" || hasSensitiveURLQuery(evidenceURL) {
				return fmt.Errorf("%s: local_use_evidence.url must be a valid HTTPS URL without credentials or fragments", prefix)
			}
			if _, err := time.Parse("2006-01-02", evidence.ReviewedAt); err != nil {
				return fmt.Errorf("%s: local_use_evidence.reviewed_at must use YYYY-MM-DD", prefix)
			}
		}
		if source.Enabled && source.License.RedistributionAllowed && source.License.CommercialUseAllowed == nil {
			return fmt.Errorf("%s: enabled redistributable source must explicitly declare commercial_use_allowed", prefix)
		}
		if source.Enabled && source.License.RedistributionAllowed && !*source.License.CommercialUseAllowed {
			return fmt.Errorf("%s: public routing-data sources must allow commercial reuse", prefix)
		}
		if source.Enabled && source.License.RedistributionAllowed && source.License.ShareAlike == nil {
			return fmt.Errorf("%s: enabled redistributable source must explicitly declare share_alike", prefix)
		}
		if source.Enabled && source.License.RedistributionAllowed && *source.License.ShareAlike {
			return fmt.Errorf("%s: public routing-data sources must not impose share-alike obligations", prefix)
		}
		if source.Enabled && source.License.AttributionRequired && strings.TrimSpace(source.License.Attribution) == "" {
			return fmt.Errorf("%s: enabled source requires an attribution statement", prefix)
		}
		if source.Category == "blocked-domains" && source.Format == "ip-list" {
			return fmt.Errorf("%s: blocked-domains cannot use ip-list format", prefix)
		}
		if (source.Category == "blocked-ipv4" || source.Category == "blocked-ipv6") && source.Format == "domain-list" {
			return fmt.Errorf("%s: IP category cannot use domain-list format", prefix)
		}
	}
	return nil
}

// ValidateForPublication applies the stricter public redistribution contract.
// Local-only feeds may be used by a private deployment but must never enter a
// public routing-data Release.
func (f SourceFile) ValidateForPublication() error {
	if err := f.Validate(); err != nil {
		return err
	}
	for _, source := range f.Sources {
		if !source.Enabled {
			continue
		}
		if !source.License.RedistributionAllowed {
			return fmt.Errorf("source %q is local-use only and cannot be used by the public routing-data workflow", source.ID)
		}
		if source.License.CommercialUseAllowed == nil || !*source.License.CommercialUseAllowed {
			return fmt.Errorf("source %q does not permit commercial reuse required by public routing-data Releases", source.ID)
		}
		if source.License.ShareAlike == nil || *source.License.ShareAlike {
			return fmt.Errorf("source %q has missing or incompatible share-alike terms for public routing-data Releases", source.ID)
		}
		if source.License.Evidence == nil || source.License.Evidence.Scope != "feed-data" {
			return fmt.Errorf("source %q lacks feed-data redistribution evidence", source.ID)
		}
	}
	return nil
}

func hasSensitiveURLQuery(value *url.URL) bool {
	for key := range value.Query() {
		key = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "-", ""), "_", ""))
		if key == "key" || key == "sig" || key == "jwt" || key == "bearer" {
			return true
		}
		for _, marker := range []string{"token", "apikey", "accesskey", "secret", "password", "passwd", "auth", "signature", "credential"} {
			if strings.Contains(key, marker) {
				return true
			}
		}
	}
	return false
}
