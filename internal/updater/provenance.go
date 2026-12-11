package updater

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	_ "embed"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/snappy"
	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

const (
	maxAttestationAPIResponse       = 2 << 20
	maxAttestationBundleCompressed  = 24 << 20
	maxAttestationBundleUncompressed = 32 << 20
	maxAttestationCandidates        = 20
	maxAttestationBundleURLLength   = 8192

	routeWeaverRepositoryID = int64(1488363084)
	routeWeaverOwnerID      = int64(364428610)

	githubOIDCIssuer = "https://token.actions.githubusercontent.com"
	githubTUFRepositoryBaseURL = "https://tuf-repo.github.com"
	slsaV1Predicate  = "https://slsa.dev/provenance/v1"
	githubBuildType       = "https://slsa-framework.github.io/github-actions-buildtypes/workflow/v1"
	githubRunnerBuilderID = "https://github.com/actions/runner/github-hosted"
	releaseWorkflow       = ".github/workflows/release.yml"
)

//go:embed trustroot/github-tuf-root.json
var githubTUFRoot []byte

type ProvenanceVerifier func(ctx context.Context, client *http.Client, repository, tag, assetName string, digest []byte) error

type githubRepositoryIdentity struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
	Visibility string `json:"visibility"`
	Owner    struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	} `json:"owner"`
}

type githubCommitResponse struct {
	SHA string `json:"sha"`
}

type githubAttestationsResponse struct {
	Attestations []githubAttestation `json:"attestations"`
}

type githubAttestation struct {
	RepositoryID int64           `json:"repository_id"`
	BundleURL    string          `json:"bundle_url"`
	Bundle       json.RawMessage `json:"bundle"`
}

type expectedProvenance struct {
	repositoryURL string
	owner         string
	workflowPath  string
	sourceRef     string
	eventName     string
	assetName     string
	commit        string
	digestHex     string
	repositoryID  int64
	ownerID       int64
}

func verifyReleaseProvenance(ctx context.Context, client *http.Client, repository, tag, assetName string, digest []byte) error {
	if client == nil {
		client = newHTTPClient()
	}
	parts := strings.Split(repository, "/")
	if !repositoryRE.MatchString(repository) || len(parts) != 2 {
		return fmt.Errorf("invalid repository for provenance verification")
	}
	if len(digest) != 32 {
		return fmt.Errorf("provenance verification requires a SHA-256 digest")
	}

	apiClient := *client
	apiClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}

	identity, err := fetchGitHubRepositoryIdentity(ctx, &apiClient, repository)
	if err != nil {
		return err
	}
	if strings.EqualFold(repository, "ZelleoO/RouteWeaver") &&
		(identity.ID != routeWeaverRepositoryID || identity.Owner.ID != routeWeaverOwnerID) {
		return fmt.Errorf("official RouteWeaver repository identity changed; refusing self-update")
	}

	commit, err := resolveGitHubTagCommit(ctx, &apiClient, repository, tag)
	if err != nil {
		return err
	}
	digestHex := hex.EncodeToString(digest)
	candidates, err := fetchGitHubAttestationBundles(ctx, &apiClient, nil, repository, digestHex, identity.ID)
	if err != nil {
		return err
	}

	trustedMaterial, err := loadGitHubTrustedMaterial(ctx, identity.Visibility)
	if err != nil {
		return fmt.Errorf("load GitHub attestation trust material: %w", err)
	}

	workflowRef := "refs/tags/" + tag
	workflowURI := "https://github.com/" + repository + "/" + releaseWorkflow + "@" + workflowRef
	certificateIdentity, err := verify.NewShortCertificateIdentity(githubOIDCIssuer, "", workflowURI, "")
	if err != nil {
		return fmt.Errorf("configure expected GitHub release workflow identity: %w", err)
	}
	var verifier *verify.Verifier
	if identity.Visibility == "public" {
		// Public GitHub repositories use the public-good Sigstore instance.
		verifier, err = verify.NewVerifier(trustedMaterial, verify.WithSignedCertificateTimestamps(1), verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	} else {
		// Private/internal repositories use the dedicated GitHub Sigstore instance and its RFC 3161 timestamp authority.
		verifier, err = verify.NewVerifier(trustedMaterial, verify.WithSignedTimestamps(1))
	}
	if err != nil {
		return fmt.Errorf("initialize Sigstore bundle verifier: %w", err)
	}

	expected := expectedProvenance{
		repositoryURL: "https://github.com/" + repository,
		owner: parts[0],
		workflowPath: releaseWorkflow,
		sourceRef: workflowRef,
		eventName: "push",
		assetName: assetName,
		commit: commit,
		digestHex: digestHex,
		repositoryID: identity.ID,
		ownerID: identity.Owner.ID,
	}
	var candidateErrors []error
	for i, rawBundle := range candidates {
		var signedBundle bundle.Bundle
		if err := signedBundle.UnmarshalJSON(rawBundle); err != nil {
			candidateErrors = append(candidateErrors, fmt.Errorf("candidate %d: invalid Sigstore bundle: %w", i+1, err))
			continue
		}
		result, err := verifier.Verify(
			&signedBundle,
			verify.NewPolicy(
				verify.WithArtifactDigest("sha256", digest),
				verify.WithCertificateIdentity(certificateIdentity),
			),
		)
		if err != nil {
			candidateErrors = append(candidateErrors, fmt.Errorf("candidate %d: cryptographic verification failed: %w", i+1, err))
			continue
		}
		if err := validateVerifiedProvenance(result, expected); err != nil {
			candidateErrors = append(candidateErrors, fmt.Errorf("candidate %d: provenance claims rejected: %w", i+1, err))
			continue
		}
		return nil
	}
	return fmt.Errorf("no GitHub attestation matched the expected RouteWeaver release workflow: %w", errors.Join(candidateErrors...))
}

func loadGitHubTrustedMaterial(ctx context.Context, visibility string) (*root.TrustedRoot, error) {
	// GitHub Actions attestations use GitHub's dedicated Sigstore trust
	// domain and RFC 3161 timestamp service, not the public-good Rekor log.
	// Keep TUF refresh enabled on every verification so trust-root rotations
	// and revocations are not hidden behind a long-lived metadata cache.
	options := tuf.DefaultOptions()
	if visibility != "public" {
		options.Root = githubTUFRoot
		options.RepositoryBaseURL = githubTUFRepositoryBaseURL
	}
	options.WithContext(ctx)
	tufClient, err := tuf.New(options)
	if err != nil {
		return nil, fmt.Errorf("initialize GitHub attestation TUF client: %w", err)
	}
	trustedMaterial, err := root.GetTrustedRoot(tufClient)
	if err != nil {
		return nil, fmt.Errorf("load GitHub attestation trusted root through TUF: %w", err)
	}
	return trustedMaterial, nil
}

func fetchGitHubRepositoryIdentity(ctx context.Context, client *http.Client, repository string) (githubRepositoryIdentity, error) {
	var identity githubRepositoryIdentity
	endpoint := apiBase + "/repos/" + repository
	if err := getGitHubJSON(ctx, client, endpoint, &identity, 64<<10); err != nil {
		return githubRepositoryIdentity{}, fmt.Errorf("read GitHub repository identity: %w", err)
	}
	parts := strings.Split(repository, "/")
	if identity.ID <= 0 || identity.Owner.ID <= 0 || (identity.Visibility != "public" && identity.Visibility != "private" && identity.Visibility != "internal") || len(parts) != 2 ||
		!strings.EqualFold(identity.FullName, repository) || !strings.EqualFold(identity.Owner.Login, parts[0]) {
		return githubRepositoryIdentity{}, fmt.Errorf("GitHub repository response has an unexpected immutable identity")
	}
	return identity, nil
}

func resolveGitHubTagCommit(ctx context.Context, client *http.Client, repository, tag string) (string, error) {
	endpoint := apiBase + "/repos/" + repository + "/commits/" + url.PathEscape(tag)
	var result githubCommitResponse
	if err := getGitHubJSON(ctx, client, endpoint, &result, 64<<10); err != nil {
		return "", fmt.Errorf("resolve release tag to source commit: %w", err)
	}
	if len(result.SHA) != 40 && len(result.SHA) != 64 {
		return "", fmt.Errorf("GitHub returned an invalid source commit (expected 40- or 64-character Git object ID) for release tag %q", tag)
	}
	if _, err := hex.DecodeString(result.SHA); err != nil {
		return "", fmt.Errorf("GitHub returned an invalid source commit for release tag %q", tag)
	}
	return strings.ToLower(result.SHA), nil
}

func getGitHubJSON(ctx context.Context, client *http.Client, endpoint string, target any, maxSize int64) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("create GitHub API request: %w", err)
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	request.Header.Set("User-Agent", "RouteWeaver-Updater/1.0")
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("request GitHub API: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub API returned %s", response.Status)
	}
	if response.ContentLength > maxSize {
		return fmt.Errorf("GitHub API response exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxSize+1))
	if err != nil {
		return fmt.Errorf("read GitHub API response: %w", err)
	}
	if int64(len(data)) > maxSize {
		return fmt.Errorf("GitHub API response exceeds size limit")
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("decode GitHub API response: %w", err)
	}
	return nil
}

func fetchGitHubAttestationBundles(ctx context.Context, apiClient, bundleClient *http.Client, repository, digestHex string, repositoryID int64) ([][]byte, error) {
	if len(digestHex) != 64 {
		return nil, fmt.Errorf("invalid SHA-256 digest for GitHub attestation lookup")
	}
	if _, err := hex.DecodeString(digestHex); err != nil {
		return nil, fmt.Errorf("invalid SHA-256 digest for GitHub attestation lookup: %w", err)
	}
	endpoint := apiBase + "/repos/" + repository + "/attestations/sha256:" + digestHex + "?predicate_type=provenance&per_page=" + strconv.Itoa(maxAttestationCandidates)
	var response githubAttestationsResponse
	if err := getGitHubJSON(ctx, apiClient, endpoint, &response, maxAttestationAPIResponse); err != nil {
		return nil, fmt.Errorf("query GitHub artifact attestations: %w", err)
	}
	if len(response.Attestations) == 0 {
		return nil, fmt.Errorf("GitHub returned no provenance attestations for the release archive")
	}
	if len(response.Attestations) >= maxAttestationCandidates {
		return nil, fmt.Errorf("GitHub returned too many attestations; refusing an incomplete candidate set")
	}

	if bundleClient == nil {
		bundleClient = newAttestationBundleHTTPClient()
	}
	var bundles [][]byte
	for _, attestation := range response.Attestations {
		if attestation.RepositoryID != repositoryID {
			continue
		}
		var data []byte
		var err error
		if len(attestation.Bundle) > 0 && string(attestation.Bundle) != "null" {
			if int64(len(attestation.Bundle)) > maxAttestationBundleUncompressed {
				err = fmt.Errorf("inline bundle exceeds size limit")
			} else {
				data = append([]byte(nil), attestation.Bundle...)
			}
		} else {
			data, err = downloadAttestationBundle(ctx, bundleClient, attestation.BundleURL)
		}
		if err != nil {
			// A malformed or unavailable candidate must not prevent a later
			// candidate for the same digest from being verified.
			continue
		}
		if len(data) == 0 {
			continue
		}
		bundles = append(bundles, data)
		if len(bundles) > maxAttestationCandidates {
			return nil, fmt.Errorf("GitHub returned too many usable attestation bundles")
		}
		}
	if len(bundles) == 0 {
		return nil, fmt.Errorf("GitHub returned no usable attestation bundle for the expected repository")
	}
	return bundles, nil
}

func validateBundleURL(raw string) (*url.URL, error) {
	if len(raw) == 0 || len(raw) > maxAttestationBundleURLLength || strings.Contains(raw, "#") {
		return nil, fmt.Errorf("attestation bundle URL is unsafe")
	}
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Scheme != "https" || parsed.Opaque != "" ||
		parsed.User != nil || parsed.Fragment != "" || parsed.Hostname() == "" ||
		(parsed.Port() != "" && parsed.Port() != "443") {
		return nil, fmt.Errorf("attestation bundle URL is unsafe")
	}
	host := strings.ToLower(parsed.Hostname())
	if net.ParseIP(host) != nil || !strings.HasSuffix(host, ".blob.core.windows.net") {
		return nil, fmt.Errorf("attestation bundle URL uses an untrusted host")
	}
	account := strings.TrimSuffix(host, ".blob.core.windows.net")
	if account == "" || strings.Contains(account, ".") || !validDNSLabel(account) {
		return nil, fmt.Errorf("attestation bundle URL has an invalid Azure storage hostname")
	}
	if parsed.RawQuery == "" {
		return nil, fmt.Errorf("attestation bundle URL is missing its signed query")
	}
	return parsed, nil
}

func validDNSLabel(label string) bool {
	if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for _, r := range label {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
			return false
		}
	}
	return true
}

func downloadAttestationBundle(ctx context.Context, client *http.Client, rawURL string) ([]byte, error) {
	parsed, err := validateBundleURL(rawURL)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("create attestation bundle request")
	}
	request.Header.Set("User-Agent", "RouteWeaver-Updater/1.0")
	request.Header.Set("Accept-Encoding", "identity")
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("download attestation bundle")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("attestation bundle storage returned %s", response.Status)
	}
	if response.ContentLength > maxAttestationBundleCompressed {
		return nil, fmt.Errorf("compressed attestation bundle exceeds size limit")
	}
	compressed, err := io.ReadAll(io.LimitReader(response.Body, maxAttestationBundleCompressed+1))
	if err != nil {
		return nil, fmt.Errorf("read attestation bundle")
	}
	if int64(len(compressed)) > maxAttestationBundleCompressed {
		return nil, fmt.Errorf("compressed attestation bundle exceeds size limit")
	}
	decodedLength, err := snappy.DecodedLen(compressed)
	if err != nil {
		return nil, fmt.Errorf("attestation bundle is not valid Snappy data")
	}
	if decodedLength < 1 || decodedLength > maxAttestationBundleUncompressed {
		return nil, fmt.Errorf("decompressed attestation bundle exceeds size limit")
	}
	decompressed, err := snappy.Decode(nil, compressed)
	if err != nil {
		return nil, fmt.Errorf("decompress attestation bundle")
	}
	if len(decompressed) != decodedLength {
		return nil, fmt.Errorf("decompressed attestation bundle length mismatch")
	}
	return decompressed, nil
}

func newAttestationBundleHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: -1}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil || port != "443" {
				return nil, fmt.Errorf("attestation storage connection must use port 443")
			}
			if _, err := validateBundleURL("https://" + net.JoinHostPort(host, port) + "/bundle?sig=required"); err != nil {
				return nil, err
			}
			addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil || len(addresses) == 0 {
				return nil, fmt.Errorf("resolve attestation storage hostname")
			}
			for _, address := range addresses {
				if !isPublicBundleAddress(address) {
					return nil, fmt.Errorf("attestation storage hostname resolved to a non-public address")
				}
			}
			var dialErrors []error
			for _, address := range addresses {
				connection, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(address.String(), port))
				if dialErr == nil {
					return connection, nil
				}
				dialErrors = append(dialErrors, dialErr)
			}
			return nil, fmt.Errorf("connect to attestation storage: %w", errors.Join(dialErrors...))
		},
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		DisableKeepAlives:     true,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func isPublicBundleAddress(address netip.Addr) bool {
	if !address.IsValid() {
		return false
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() || address.IsLoopback() ||
		address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() ||
		address.IsMulticast() || address.IsUnspecified() {
		return false
	}
	for _, prefix := range []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2001::/23"),
	} {
		if prefix.Contains(address) {
			return false
		}
	}
	return true
}

func validateVerifiedProvenance(result *verify.VerificationResult, expected expectedProvenance) error {
	if result == nil || result.Statement == nil || result.Signature == nil || result.Signature.Certificate == nil {
		return fmt.Errorf("verified bundle is missing its signed statement or certificate summary")
	}
	statement := result.Statement
	if statement.Type != "https://in-toto.io/Statement/v1" || statement.PredicateType != slsaV1Predicate {
		return fmt.Errorf("attestation is not an in-toto SLSA v1 provenance statement")
	}
	subjects := make([]provenanceSubject, 0, len(statement.Subject))
	for _, subject := range statement.Subject {
		if subject != nil {
			subjects = append(subjects, provenanceSubject{Name: subject.Name, Digest: subject.Digest})
		}
	}
	if err := validateReleaseSubjects(subjects, expected); err != nil {
		return err
	}
	if statement.Predicate == nil {
		return fmt.Errorf("SLSA provenance predicate is missing")
	}
	return validateSLSAClaims(statement.Predicate.AsMap(), result.Signature.Certificate, expected)
}

type provenanceSubject struct {
	Name   string
	Digest map[string]string
}

func validateReleaseSubjects(subjects []provenanceSubject, expected expectedProvenance) error {
	matchingSubjects := 0
	for _, subject := range subjects {
		if path.Base(subject.Name) == expected.assetName && subject.Digest["sha256"] == expected.digestHex {
			matchingSubjects++
		}
	}
	if matchingSubjects != 1 {
		return fmt.Errorf("provenance must contain exactly one subject matching the selected release asset name and digest")
	}
	return nil
}

func validateSLSAClaims(predicate map[string]any, cert *certificate.Summary, expected expectedProvenance) error {
	workflowRef := expected.sourceRef
	workflowURI := expected.repositoryURL + "/" + expected.workflowPath + "@" + workflowRef

	buildDefinition, ok := predicate["buildDefinition"].(map[string]any)
	if !ok || buildDefinition["buildType"] != githubBuildType {
		return fmt.Errorf("unexpected SLSA build type")
	}
	external, ok := buildDefinition["externalParameters"].(map[string]any)
	if !ok {
		return fmt.Errorf("SLSA external workflow parameters are missing")
	}
	workflow, ok := external["workflow"].(map[string]any)
	if !ok || workflow["repository"] != expected.repositoryURL ||
		workflow["ref"] != workflowRef || workflow["path"] != expected.workflowPath {
		return fmt.Errorf("SLSA workflow repository, ref, or path does not match the release")
	}
	internal, ok := buildDefinition["internalParameters"].(map[string]any)
	if !ok {
		return fmt.Errorf("SLSA internal GitHub parameters are missing")
	}
	github, ok := internal["github"].(map[string]any)
	if !ok || github["repository_id"] != strconv.FormatInt(expected.repositoryID, 10) ||
		github["repository_owner_id"] != strconv.FormatInt(expected.ownerID, 10) ||
		github["event_name"] != expected.eventName {
		return fmt.Errorf("SLSA GitHub repository identity or runner environment does not match")
	}
	dependencies, ok := buildDefinition["resolvedDependencies"].([]any)
	if !ok || len(dependencies) != 1 {
		return fmt.Errorf("SLSA provenance must contain exactly one resolved source dependency")
	}
	dependency, ok := dependencies[0].(map[string]any)
	if !ok || dependency["uri"] != "git+"+expected.repositoryURL+"@"+workflowRef {
		return fmt.Errorf("SLSA source dependency URI does not match the release tag")
	}
	dependencyDigest, ok := dependency["digest"].(map[string]any)
	if !ok || dependencyDigest["gitCommit"] != expected.commit {
		return fmt.Errorf("SLSA source dependency commit does not match the release tag")
	}
	runDetails, ok := predicate["runDetails"].(map[string]any)
	if !ok {
		return fmt.Errorf("SLSA run details are missing")
	}
	builder, ok := runDetails["builder"].(map[string]any)
	if !ok || builder["id"] != githubRunnerBuilderID {
		return fmt.Errorf("SLSA builder identity does not match the release workflow")
	}
	metadata, ok := runDetails["metadata"].(map[string]any)
	if !ok {
		return fmt.Errorf("SLSA run metadata is missing")
	}
	invocationID, ok := metadata["invocationId"].(string)
	prefix := expected.repositoryURL + "/actions/runs/"
	if !ok || !strings.HasPrefix(invocationID, prefix) || !validInvocationID(invocationID, prefix) {
		return fmt.Errorf("SLSA invocation ID does not belong to the expected repository")
	}

	if cert.Issuer != githubOIDCIssuer || cert.SubjectAlternativeName != workflowURI ||
		cert.SourceRepositoryURI != expected.repositoryURL ||
		cert.SourceRepositoryDigest != expected.commit ||
		cert.SourceRepositoryRef != workflowRef ||
		cert.SourceRepositoryIdentifier != strconv.FormatInt(expected.repositoryID, 10) ||
		cert.SourceRepositoryOwnerURI != "https://github.com/"+expected.owner ||
		cert.SourceRepositoryOwnerIdentifier != strconv.FormatInt(expected.ownerID, 10) ||
		cert.BuildConfigURI != workflowURI || cert.BuildConfigDigest != expected.commit ||
		cert.BuildSignerURI != workflowURI || cert.BuildSignerDigest != expected.commit ||
		cert.RunnerEnvironment != "github-hosted" || cert.BuildTrigger != expected.eventName {
		return fmt.Errorf("verified Fulcio certificate extensions do not match the expected repository, source commit, and release workflow")
	}
	return nil
}

func validInvocationID(value, prefix string) bool {
	rest := strings.TrimPrefix(value, prefix)
	parts := strings.Split(rest, "/attempts/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	_, runErr := strconv.ParseUint(parts[0], 10, 64)
	_, attemptErr := strconv.ParseUint(parts[1], 10, 64)
	return runErr == nil && attemptErr == nil
}
