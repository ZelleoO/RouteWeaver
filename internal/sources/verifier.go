package sources

import (
	"fmt"
	"time"
)

// SourceSignatureVerifier verifies a source-specific signed envelope and returns
// the canonical bytes that may be passed to the configured source parser.
// Implementations must verify authenticity before interpreting payload content.
type SourceSignatureVerifier interface {
	Verify(data []byte, publicKey string, maxAge time.Duration, now time.Time) ([]byte, SignatureMetadata, error)
}

type snyferExactListVerifier struct{}

func (snyferExactListVerifier) Verify(data []byte, publicKey string, maxAge time.Duration, now time.Time) ([]byte, SignatureMetadata, error) {
	return VerifySnyferSignedFeed(data, publicKey, maxAge, now)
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
