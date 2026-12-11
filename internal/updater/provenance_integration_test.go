//go:build integration

package updater

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

func TestGitHubSLSAV1BundleAgainstLiveGitHubTUF(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	trustedRoot, err := loadGitHubTrustedMaterial(ctx)
	if err != nil {
		t.Fatalf("load current GitHub TUF trust material: %v", err)
	}
	if len(trustedRoot.FulcioCertificateAuthorities()) == 0 {
		t.Fatal("GitHub trusted root contains no Fulcio certificate authorities")
	}
	if len(trustedRoot.TimestampingAuthorities()) == 0 {
		t.Fatal("GitHub trusted root contains no timestamping authorities")
	}

	bundleBytes, err := os.ReadFile(filepath.Join("testdata", "github-provenance-bundle-v0.3.json"))
	if err != nil {
		t.Fatal(err)
	}
	var signedBundle bundle.Bundle
	if err := signedBundle.UnmarshalJSON(bundleBytes); err != nil {
		t.Fatalf("parse GitHub Sigstore v0.3 bundle: %v", err)
	}

	digest, err := hex.DecodeString("ae57936def59bc4c75edd3a837d89bcefc6d3a5e31d55a6fa7a71624f92c3c3b")
	if err != nil {
		t.Fatal(err)
	}
	expected := expectedProvenance{
		repositoryURL: "https://github.com/actions/attest-demo",
		owner: "actions",
		workflowPath: ".github/workflows/build-python.yml",
		sourceRef: "refs/heads/main",
		eventName: "workflow_dispatch",
		assetName: "github_provenance_demo-0.0.12-py3-none-any.whl",
		commit: "a6c23b9806c593664f68637c8f9d45dfcf98b2db",
		digestHex: "ae57936def59bc4c75edd3a837d89bcefc6d3a5e31d55a6fa7a71624f92c3c3b",
		repositoryID: 763287532,
		ownerID: 44036562,
	}
	workflowIdentity := expected.repositoryURL + "/" + expected.workflowPath + "@" + expected.sourceRef
	identity, err := verify.NewShortCertificateIdentity(githubOIDCIssuer, "", workflowIdentity, "")
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := verify.NewVerifier(trustedRoot, verify.WithSignedTimestamps(1))
	if err != nil {
		t.Fatalf("initialize GitHub Sigstore verifier: %v", err)
	}
	result, err := verifier.Verify(
		&signedBundle,
		verify.NewPolicy(
			verify.WithArtifactDigest("sha256", digest),
			verify.WithCertificateIdentity(identity),
		),
	)
	if err != nil {
		t.Fatalf("verify GitHub signature, certificate identity and RFC 3161 timestamp: %v", err)
	}
	if err := validateVerifiedProvenance(result, expected); err != nil {
		t.Fatalf("validate GitHub SLSA v1 predicate and Fulcio certificate extensions: %v", err)
	}
}
