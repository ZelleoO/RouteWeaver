package sources

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// SourceSignatureVerifier verifies a source-specific signed envelope and returns
// the canonical bytes that may be passed to the configured source parser.
// Implementations must verify authenticity before interpreting payload content.
type SourceSignatureVerifier interface {
	Verify(data []byte, publicKey string, maxAge time.Duration, now time.Time) ([]byte, SignatureMetadata, error)
	ValidateMetadata(metadata SignatureMetadata) bool
	ValidatePayload(metadata SignatureMetadata, rawSHA256 string, parsed ParsedList) bool
}

type snyferExactListVerifier struct{}

func (snyferExactListVerifier) Verify(data []byte, publicKey string, maxAge time.Duration, now time.Time) ([]byte, SignatureMetadata, error) {
	return VerifySnyferSignedFeed(data, publicKey, maxAge, now)
}

func (snyferExactListVerifier) ValidateMetadata(metadata SignatureMetadata) bool {
	return metadata.Type == "ed25519-snyfer-exact-list" &&
		metadata.Version > 0 && validStateTimestamp(metadata.BuiltAt) &&
		metadata.Version == metadata.BuiltAt.Unix() &&
		validStateTimestamp(metadata.VerifiedAt) &&
		!metadata.VerifiedAt.Add(5*time.Minute).Before(metadata.BuiltAt) &&
		validSHA256(metadata.KeySHA256) &&
		validSHA256(metadata.EnvelopeSHA256) &&
		validSHA256(metadata.DomainsSHA256)
}

func (snyferExactListVerifier) ValidatePayload(metadata SignatureMetadata, rawSHA256 string, parsed ParsedList) bool {
	if metadata.EnvelopeSHA256 != rawSHA256 || len(parsed.Prefixes) != 0 {
		return false
	}
	digest := sha256.Sum256([]byte(strings.Join(parsed.Domains, "\n") + "\n"))
	return hex.EncodeToString(digest[:]) == metadata.DomainsSHA256
}

// signatureVerifiers is intentionally an explicit allowlist. Unknown verifier
// types fail closed; adding a provider requires a reviewed implementation and
// corresponding configuration/state validation.
var signatureVerifiers = map[string]SourceSignatureVerifier{
	"ed25519-snyfer-exact-list": snyferExactListVerifier{},
}

func verifySourceSignature(signatureType string, data []byte, publicKey string, maxAge time.Duration, now time.Time) ([]byte, SignatureMetadata, error) {
	verifier, ok := signatureVerifiers[signatureType]
	if !ok {
		return nil, SignatureMetadata{}, fmt.Errorf("unsupported signature type %q", signatureType)
	}
	body, metadata, err := verifier.Verify(data, publicKey, maxAge, now)
	if err != nil {
		return nil, SignatureMetadata{}, err
	}
	if metadata.Type != signatureType {
		return nil, SignatureMetadata{}, fmt.Errorf("signature verifier returned metadata for type %q, expected %q", metadata.Type, signatureType)
	}
	return body, metadata, nil
}
