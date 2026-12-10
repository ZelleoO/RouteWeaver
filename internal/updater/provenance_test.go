package updater

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/snappy"
	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

type provenanceTestRoundTripper func(*http.Request) (*http.Response, error)

func (fn provenanceTestRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestSigstoreGoVerifierAcceptsGitHubSLSAV1BundleV03(t *testing.T) {
	bundleBytes, err := os.ReadFile(filepath.Join("testdata", "github-provenance-bundle-v0.3.json"))
	if err != nil {
		t.Fatal(err)
	}
	rootBytes, err := os.ReadFile(filepath.Join("testdata", "github-provenance-trusted-root.json"))
	if err != nil {
		t.Fatal(err)
	}
	var signedBundle bundle.Bundle
	if err := signedBundle.UnmarshalJSON(bundleBytes); err != nil {
		t.Fatalf("parse GitHub Sigstore v0.3 bundle: %v", err)
	}
	trustedRoot, err := root.NewTrustedRootFromJSON(rootBytes)
	if err != nil {
		t.Fatalf("parse GitHub fixture trusted root: %v", err)
	}
	verifier, err := verify.NewVerifier(trustedRoot, verify.WithSignedTimestamps(1))
	if err != nil {
		t.Fatalf("initialize Sigstore verifier: %v", err)
	}
	digest, err := hex.DecodeString("ae57936def59bc4c75edd3a837d89bcefc6d3a5e31d55a6fa7a71624f92c3c3b")
	if err != nil {
		t.Fatal(err)
	}
	result, err := verifier.Verify(
		&signedBundle,
		verify.NewPolicy(
			verify.WithArtifactDigest("sha256", digest),
			verify.WithoutIdentitiesUnsafe(),
		),
	)
	if err != nil {
		t.Fatalf("verify GitHub Sigstore v0.3 signature, certificate, SCT, Rekor proof and observer timestamp: %v", err)
	}
	if result == nil || result.Statement == nil || result.Signature == nil || result.Signature.Certificate == nil {
		t.Fatal("Sigstore verifier returned an incomplete verification result")
	}
	if result.Statement.Type != "https://in-toto.io/Statement/v1" || result.Statement.PredicateType != slsaV1Predicate {
		t.Fatalf("unexpected verified GitHub statement type/predicate: %q / %q", result.Statement.Type, result.Statement.PredicateType)
	}
	cert := result.Signature.Certificate
	t.Logf("verified GitHub certificate summary: %+v", cert)
	expected := expectedProvenance{
		repositoryURL: "https://github.com/actions/attest-demo",
		owner: "actions",
		sourceRef: "refs/heads/main",
		eventName: "workflow_dispatch",
		assetName: "github_provenance_demo-0.0.12-py3-none-any.whl",
		commit: "a6c23b9806c593664f68637c8f9d45dfcf98b2db",
		digestHex: "ae57936def59bc4c75edd3a837d89bcefc6d3a5e31d55a6fa7a71624f92c3c3b",
		repositoryID: 763287532,
		ownerID: 44036562,
	}
	if err := validateVerifiedProvenance(result, expected); err != nil {
		t.Fatalf("validate real GitHub SLSA v1 predicate and Fulcio extensions: %v", err)
	}
}

func TestSigstoreGoVerifierAcceptsUpstreamPublicGoodFixture(t *testing.T) {
	fixtureDir := filepath.Join("testdata")
	bundleBytes, err := os.ReadFile(filepath.Join(fixtureDir, "sigstore-public-good-bundle.json"))
	if err != nil {
		t.Fatal(err)
	}
	rootBytes, err := os.ReadFile(filepath.Join(fixtureDir, "sigstore-public-good-root.json"))
	if err != nil {
		t.Fatal(err)
	}
	var signedBundle bundle.Bundle
	if err := signedBundle.UnmarshalJSON(bundleBytes); err != nil {
		t.Fatalf("parse upstream Sigstore bundle: %v", err)
	}
	trustedRoot, err := root.NewTrustedRootFromJSON(rootBytes)
	if err != nil {
		t.Fatalf("parse upstream Sigstore trusted root: %v", err)
	}
	verifier, err := verify.NewVerifier(
		trustedRoot,
		verify.WithSignedCertificateTimestamps(1),
		verify.WithTransparencyLog(1),
		verify.WithObserverTimestamps(1),
	)
	if err != nil {
		t.Fatalf("initialize Sigstore verifier: %v", err)
	}
	digest, err := hex.DecodeString("76176ffa33808b54602c7c35de5c6e9a4deb96066dba6533f50ac234f4f1f4c6b3527515dc17c06fbe2860030f410eee69ea20079bd3a2c6f3dcf3b329b10751")
	if err != nil {
		t.Fatal(err)
	}
	identity, err := verify.NewShortCertificateIdentity(
		githubOIDCIssuer,
		"",
		"https://github.com/sigstore/sigstore-js/.github/workflows/release.yml@refs/heads/main",
		"",
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := verifier.Verify(
		&signedBundle,
		verify.NewPolicy(
			verify.WithArtifactDigest("sha512", digest),
			verify.WithCertificateIdentity(identity),
		),
	)
	if err != nil {
		t.Fatalf("verify upstream Sigstore signature, certificate, SCT, Rekor proof and observer timestamp: %v", err)
	}
	if result == nil || result.Statement == nil || result.Signature == nil || result.Signature.Certificate == nil {
		t.Fatal("Sigstore verifier returned an incomplete verification result")
	}
}

func TestValidInvocationID(t *testing.T) {
	const prefix = "https://github.com/ZelleoO/RouteWeaver/actions/runs/"
	if !validInvocationID(prefix+"123456/attempts/2", prefix) {
		t.Fatal("valid GitHub Actions invocation ID was rejected")
	}
	for _, value := range []string{
		"https://github.com/attacker/repo/actions/runs/123/attempts/1",
		prefix + "not-a-number/attempts/1",
		prefix + "123/attempts/not-a-number",
		prefix + "123",
		prefix + "123/attempts/1/extra",
		prefix + "../1/attempts/1",
	} {
		if validInvocationID(value, prefix) {
			t.Errorf("invalid GitHub Actions invocation ID was accepted: %q", value)
		}
	}
}

func TestGitHubTUFBootstrapRootIsEmbedded(t *testing.T) {
	if len(githubTUFRoot) == 0 {
		t.Fatal("GitHub attestation TUF bootstrap root is empty")
	}
	var envelope map[string]any
	if err := json.Unmarshal(githubTUFRoot, &envelope); err != nil {
		t.Fatalf("decode embedded GitHub TUF bootstrap root: %v", err)
	}
	signed, ok := envelope["signed"].(map[string]any)
	if !ok || signed["_type"] != "root" || signed["version"] == nil {
		t.Fatal("embedded GitHub TUF bootstrap root has an invalid signed root envelope")
	}
	if _, ok := signed["keys"].(map[string]any); !ok {
		t.Fatal("embedded GitHub TUF bootstrap root has no key set")
	}
	if _, ok := signed["roles"].(map[string]any); !ok {
		t.Fatal("embedded GitHub TUF bootstrap root has no role thresholds")
	}
}

func TestValidateBundleURL(t *testing.T) {
	valid := "https://tmastaging.blob.core.windows.net/attestations/1.json.sn?sig=temporary"
	if _, err := validateBundleURL(valid); err != nil {
		t.Fatalf("valid Azure Blob SAS URL rejected: %v", err)
	}
	for _, raw := range []string{
		"http://tmastaging.blob.core.windows.net/a?sig=x",
		"https://user@tmastaging.blob.core.windows.net/a?sig=x",
		"https://tmastaging.blob.core.windows.net:444/a?sig=x",
		"https://127.0.0.1/a?sig=x",
		"https://blob.core.windows.net/a?sig=x",
		"https://evilblob.core.windows.net/a?sig=x",
		"https://a.b.blob.core.windows.net/a?sig=x",
		"https://tmastaging.blob.core.windows.net/a",
		"https://tmastaging.blob.core.windows.net/a?sig=x#fragment",
		"https://tmastaging.blob.core.windows.net/a?sig=x#",
		strings.Repeat("x", maxAttestationBundleURLLength+1),
		"https://tmastaging.blob.core.windows.net.evil.example/a?sig=x",
	} {
		t.Run(raw, func(t *testing.T) {
			if _, err := validateBundleURL(raw); err == nil {
				t.Fatalf("unsafe bundle URL was accepted: %s", raw)
			}
		})
	}
}

func TestIsPublicBundleAddress(t *testing.T) {
	for _, raw := range []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.1.1", "100.64.0.1", "192.0.2.1", "198.18.0.1",
		"198.51.100.1", "203.0.113.1", "224.0.0.1", "240.0.0.1",
		"::1", "fc00::1", "fe80::1", "ff02::1", "2001:db8::1",
	} {
		address := netip.MustParseAddr(raw)
		if isPublicBundleAddress(address) {
			t.Errorf("non-public address was accepted: %s", raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		address := netip.MustParseAddr(raw)
		if !isPublicBundleAddress(address) {
			t.Errorf("public address was rejected: %s", raw)
		}
	}
}

func TestFetchGitHubAttestationBundlesSnappyURL(t *testing.T) {
	const digest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const apiURL = apiBase + "/repos/owner/repo/attestations/sha256:" + digest + "?predicate_type=provenance&per_page=20"
	const bundleURL = "https://tmastaging.blob.core.windows.net/attestations/1.json.sn?sig=test"
	payload := []byte(`{"mediaType":"application/vnd.dev.sigstore.bundle+json;version=0.3"}`)
	compressed := snappy.Encode(nil, payload)

	apiClient := &http.Client{Transport: provenanceTestRoundTripper(func(request *http.Request) (*http.Response, error) {
		if request.URL.String() != apiURL {
			return nil, fmt.Errorf("unexpected GitHub API URL: %s", request.URL)
		}
		body, _ := json.Marshal(githubAttestationsResponse{Attestations: []githubAttestation{{RepositoryID: 42, BundleURL: bundleURL}}})
		return provenanceTestResponse(request, body), nil
	})}
	bundleClient := &http.Client{Transport: provenanceTestRoundTripper(func(request *http.Request) (*http.Response, error) {
		if request.URL.String() != bundleURL {
			return nil, fmt.Errorf("unexpected bundle URL: %s", request.URL)
		}
		return provenanceTestResponse(request, compressed), nil
	})}

	bundles, err := fetchGitHubAttestationBundles(context.Background(), apiClient, bundleClient, "owner/repo", digest, 42)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundles) != 1 || !bytes.Equal(bundles[0], payload) {
		t.Fatalf("bundle bytes = %q, want %q", bundles, payload)
	}
}

func TestFetchGitHubAttestationBundlesRejectsRepositoryMismatch(t *testing.T) {
	const digest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const apiURL = apiBase + "/repos/owner/repo/attestations/sha256:" + digest + "?predicate_type=provenance&per_page=20"
	apiClient := &http.Client{Transport: provenanceTestRoundTripper(func(request *http.Request) (*http.Response, error) {
		body, _ := json.Marshal(githubAttestationsResponse{Attestations: []githubAttestation{{RepositoryID: 99, Bundle: json.RawMessage(`{}`)}}})
		return provenanceTestResponse(request, body), nil
	})}
	_, err := fetchGitHubAttestationBundles(context.Background(), apiClient, nil, "owner/repo", digest, 42)
	if err == nil || !strings.Contains(err.Error(), "no usable attestation") {
		t.Fatalf("expected repository identity mismatch to fail, got %v", err)
	}
	_ = apiURL
}

func provenanceTestResponse(request *http.Request, body []byte) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Status: "200 OK",
		Header: make(http.Header),
		Body: ioNopCloser{Reader: bytes.NewReader(body)},
		ContentLength: int64(len(body)),
		Request: request,
	}
}

type ioNopCloser struct { *bytes.Reader }
func (r ioNopCloser) Close() error { return nil }

func validExpectedProvenance() expectedProvenance {
	return expectedProvenance{
		repositoryURL: "https://github.com/ZelleoO/RouteWeaver",
		owner: "ZelleoO",
		sourceRef: "refs/tags/v1.2.3",
		eventName: "push",
		assetName: "routeweaver-v1.2.3-linux-amd64.tar.gz",
		commit: "0123456789abcdef0123456789abcdef01234567",
		digestHex: strings.Repeat("a", 64),
		repositoryID: routeWeaverRepositoryID,
		ownerID: routeWeaverOwnerID,
	}
}

func validSLSAPredicate(expected expectedProvenance) map[string]any {
	workflowRef := expected.sourceRef
	return map[string]any{
		"buildDefinition": map[string]any{
			"buildType": githubBuildType,
			"externalParameters": map[string]any{
				"workflow": map[string]any{
					"repository": expected.repositoryURL,
					"ref": workflowRef,
					"path": releaseWorkflow,
				},
			},
			"internalParameters": map[string]any{
				"github": map[string]any{
					"repository_id": fmt.Sprint(expected.repositoryID),
					"repository_owner_id": fmt.Sprint(expected.ownerID),
					"event_name": expected.eventName,
				},
			},
			"resolvedDependencies": []any{
				map[string]any{
					"uri": "git+" + expected.repositoryURL + "@" + workflowRef,
					"digest": map[string]any{"gitCommit": expected.commit},
				},
			},
		},
		"runDetails": map[string]any{
			"builder": map[string]any{"id": githubRunnerBuilderID},
			"metadata": map[string]any{"invocationId": expected.repositoryURL + "/actions/runs/12345/attempts/1"},
		},
	}
}

func validCertificateSummary(expected expectedProvenance) *certificate.Summary {
	workflowURI := expected.repositoryURL + "/" + releaseWorkflow + "@" + expected.sourceRef
	return &certificate.Summary{
		CertificateIssuer: "Fulcio",
		SubjectAlternativeName: workflowURI,
		Extensions: certificate.Extensions{
			Issuer: githubOIDCIssuer,
			SourceRepositoryURI: expected.repositoryURL,
			SourceRepositoryDigest: expected.commit,
			SourceRepositoryRef: expected.sourceRef,
			SourceRepositoryIdentifier: fmt.Sprint(expected.repositoryID),
			SourceRepositoryOwnerURI: "https://github.com/" + expected.owner,
			SourceRepositoryOwnerIdentifier: fmt.Sprint(expected.ownerID),
			BuildConfigURI: workflowURI,
			BuildConfigDigest: expected.commit,
			BuildSignerURI: workflowURI,
			BuildSignerDigest: expected.commit,
			RunnerEnvironment: "github-hosted",
			BuildTrigger: expected.eventName,
		},
	}
}

func TestValidateReleaseSubjectsAllowsOtherAssetsInSharedBundle(t *testing.T) {
	expected := validExpectedProvenance()
	subjects := []provenanceSubject{
		{Name: "dist/routeweaver-v1.2.3-windows-amd64.zip", Digest: map[string]string{"sha256": strings.Repeat("b", 64)}},
		{Name: "dist/" + expected.assetName, Digest: map[string]string{"sha256": expected.digestHex}},
		{Name: "dist/SHA256SUMS", Digest: map[string]string{"sha256": strings.Repeat("c", 64)}},
	}
	if err := validateReleaseSubjects(subjects, expected); err != nil {
		t.Fatalf("multi-subject bundle containing the selected archive was rejected: %v", err)
	}
}

func TestValidateReleaseSubjectsRejectsMissingOrDuplicateTarget(t *testing.T) {
	expected := validExpectedProvenance()
	cases := []struct {
		name string
		subjects []provenanceSubject
	}{
		{
			name: "missing target",
			subjects: []provenanceSubject{{Name: "routeweaver-other.zip", Digest: map[string]string{"sha256": expected.digestHex}}},
		},
		{
			name: "wrong digest",
			subjects: []provenanceSubject{{Name: expected.assetName, Digest: map[string]string{"sha256": strings.Repeat("b", 64)}}},
		},
		{
			name: "duplicate target",
			subjects: []provenanceSubject{
				{Name: expected.assetName, Digest: map[string]string{"sha256": expected.digestHex}},
				{Name: "dist/" + expected.assetName, Digest: map[string]string{"sha256": expected.digestHex}},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateReleaseSubjects(tc.subjects, expected); err == nil {
				t.Fatal("invalid release subject set was accepted")
			}
		})
	}
}

func TestValidateSLSAClaimsAcceptsExpectedRelease(t *testing.T) {
	expected := validExpectedProvenance()
	if err := validateSLSAClaims(validSLSAPredicate(expected), validCertificateSummary(expected), expected); err != nil {
		t.Fatalf("valid SLSA provenance rejected: %v", err)
	}
}

func TestValidateSLSAClaimsRejectsMismatchedProvenance(t *testing.T) {
	cases := []struct {
		name string
		mutate func(map[string]any, *certificate.Summary)
	}{
		{"wrong repository", func(p map[string]any, _ *certificate.Summary) {
			p["buildDefinition"].(map[string]any)["externalParameters"].(map[string]any)["workflow"].(map[string]any)["repository"] = "https://github.com/attacker/RouteWeaver"
		}},
		{"wrong tag", func(p map[string]any, _ *certificate.Summary) {
			p["buildDefinition"].(map[string]any)["externalParameters"].(map[string]any)["workflow"].(map[string]any)["ref"] = "refs/tags/v9.9.9"
		}},
		{"wrong workflow path", func(p map[string]any, _ *certificate.Summary) {
			p["buildDefinition"].(map[string]any)["externalParameters"].(map[string]any)["workflow"].(map[string]any)["path"] = ".github/workflows/other.yml"
		}},
		{"wrong repository ID", func(p map[string]any, _ *certificate.Summary) {
			p["buildDefinition"].(map[string]any)["internalParameters"].(map[string]any)["github"].(map[string]any)["repository_id"] = "1"
		}},
		{"wrong source commit", func(p map[string]any, _ *certificate.Summary) {
			p["buildDefinition"].(map[string]any)["resolvedDependencies"].([]any)[0].(map[string]any)["digest"].(map[string]any)["gitCommit"] = strings.Repeat("f", 40)
		}},
		{"wrong event", func(p map[string]any, _ *certificate.Summary) {
			p["buildDefinition"].(map[string]any)["internalParameters"].(map[string]any)["github"].(map[string]any)["event_name"] = "workflow_dispatch"
		}},
		{"wrong builder", func(p map[string]any, _ *certificate.Summary) {
			p["runDetails"].(map[string]any)["builder"].(map[string]any)["id"] = "https://github.com/attacker/runner"
		}},
		{"wrong invocation", func(p map[string]any, _ *certificate.Summary) {
			p["runDetails"].(map[string]any)["metadata"].(map[string]any)["invocationId"] = "https://github.com/attacker/repo/actions/runs/1/attempts/1"
		}},
		{"wrong certificate source", func(_ map[string]any, c *certificate.Summary) {
			c.SourceRepositoryDigest = strings.Repeat("f", 40)
		}},
		{"wrong certificate signer", func(_ map[string]any, c *certificate.Summary) {
			c.BuildSignerURI = "https://github.com/attacker/workflow.yml@refs/tags/v1.2.3"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expected := validExpectedProvenance()
			predicate := validSLSAPredicate(expected)
			cert := validCertificateSummary(expected)
			tc.mutate(predicate, cert)
			if err := validateSLSAClaims(predicate, cert, expected); err == nil {
				t.Fatal("mismatched provenance was accepted")
			}
		})
	}
}

func TestIsPublicBundleAddressRejectsNonGlobalDNSResults(t *testing.T) {
	if isPublicBundleAddress(netip.MustParseAddr("100.64.0.1")) {
		t.Fatal("CGNAT address was accepted")
	}
	if isPublicBundleAddress(netip.MustParseAddr("192.0.2.1")) {
		t.Fatal("documentation address was accepted")
	}
	if isPublicBundleAddress(netip.MustParseAddr("2001:db8::1")) {
		t.Fatal("IPv6 documentation address was accepted")
	}
	if !isPublicBundleAddress(netip.MustParseAddr("1.1.1.1")) {
		t.Fatal("public resolver address was rejected")
	}
	if net.ParseIP("1.1.1.1") == nil {
		t.Fatal("test setup failure")
	}
}
