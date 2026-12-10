package sources

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ZelleoO/RouteWeaver/internal/config"
	"github.com/ZelleoO/RouteWeaver/internal/routing"
)

type SignatureMetadata struct {
	Type           string    `json:"type"`
	Version        int64     `json:"version"`
	BuiltAt        time.Time `json:"built_at"`
	VerifiedAt     time.Time `json:"verified_at"`
	KeySHA256      string    `json:"key_sha256"`
	EnvelopeSHA256 string    `json:"envelope_sha256"`
	DomainsSHA256  string    `json:"domains_sha256"`
}

type snyferSignedEnvelope struct {
	Version   int64    `json:"version"`
	BuiltAt   string   `json:"builtAt"`
	Domains   []string `json:"domains"`
	Signature string   `json:"sig"`
}

// SignatureKeyFingerprint returns the stable SHA-256 fingerprint of a configured
// base64-encoded Ed25519 public key.
func SignatureKeyFingerprint(publicKeyBase64 string) (string, error) {
	publicKey, err := base64.StdEncoding.DecodeString(publicKeyBase64)
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return "", fmt.Errorf("invalid pinned Ed25519 public key")
	}
	digest := sha256.Sum256(publicKey)
	return hex.EncodeToString(digest[:]), nil
}

// VerifySnyferSignedFeed verifies the upstream Ed25519 envelope before returning
// any domain data to the parser. The signed message format is defined by the
// upstream Snyfer publisher: version, builtAt, count and SHA-256 of JSON domains.
func VerifySnyferSignedFeed(data []byte, publicKeyBase64 string, maxAge time.Duration, now time.Time) ([]byte, SignatureMetadata, error) {
	var metadata SignatureMetadata
	if maxAge <= 0 || maxAge > 30*24*time.Hour {
		return nil, metadata, fmt.Errorf("signature max age must be in (0, 720h]")
	}
	if now.IsZero() {
		return nil, metadata, fmt.Errorf("verification clock is required")
	}
	now = now.UTC()

	publicKey, err := base64.StdEncoding.DecodeString(publicKeyBase64)
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return nil, metadata, fmt.Errorf("invalid pinned Ed25519 public key")
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var envelope snyferSignedEnvelope
	if err := decoder.Decode(&envelope); err != nil {
		return nil, metadata, fmt.Errorf("decode signed source envelope: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, metadata, fmt.Errorf("signed source envelope contains trailing JSON data")
		}
		return nil, metadata, fmt.Errorf("signed source envelope has invalid trailing data: %w", err)
	}
	if envelope.Version <= 0 || len(envelope.Domains) == 0 || len(envelope.Domains) > 1_000_000 {
		return nil, metadata, fmt.Errorf("signed source envelope has invalid version or domain count")
	}
	builtAt, err := time.Parse(time.RFC3339Nano, envelope.BuiltAt)
	if err != nil {
		return nil, metadata, fmt.Errorf("invalid signed source builtAt timestamp: %w", err)
	}
	age := now.Sub(builtAt)
	if age < -5*time.Minute {
		return nil, metadata, fmt.Errorf("signed source timestamp is too far in the future")
	}
	if age > maxAge {
		return nil, metadata, fmt.Errorf("signed source is stale: age %s exceeds max_age %s", age.Round(time.Second), maxAge)
	}
	if envelope.Version != builtAt.Unix() {
		return nil, metadata, fmt.Errorf("signed source version does not match builtAt Unix timestamp")
	}

	signature, err := base64.RawURLEncoding.DecodeString(envelope.Signature)
	if err != nil || len(signature) != ed25519.SignatureSize ||
		base64.RawURLEncoding.EncodeToString(signature) != envelope.Signature {
		return nil, metadata, fmt.Errorf("invalid canonical Ed25519 signature encoding")
	}
	domainsJSON, err := json.Marshal(envelope.Domains)
	if err != nil {
		return nil, metadata, fmt.Errorf("encode signed domain list: %w", err)
	}
	domainsDigest := sha256.Sum256(domainsJSON)
	message := fmt.Sprintf("snyfer-exact-list|v=%d|builtAt=%s|count=%d|sha256=%s",
		envelope.Version, envelope.BuiltAt, len(envelope.Domains), hex.EncodeToString(domainsDigest[:]))
	if !ed25519.Verify(ed25519.PublicKey(publicKey), []byte(message), signature) {
		return nil, metadata, fmt.Errorf("Ed25519 signature verification failed")
	}

	// Only inspect individual domain values after cryptographic authenticity has
	// been established. Before this point the payload is treated as opaque data.
	for i, domain := range envelope.Domains {
		normalized, normalizeErr := routing.NormalizeDomain(domain)
		if normalizeErr != nil || normalized != domain {
			return nil, metadata, fmt.Errorf("signed source contains a non-canonical domain at index %d", i)
		}
		if i > 0 && envelope.Domains[i-1] >= domain {
			return nil, metadata, fmt.Errorf("signed source domains are not strictly sorted and unique")
		}
	}


	domainBytes := []byte(strings.Join(envelope.Domains, "\n") + "\n")
	envelopeDigest := sha256.Sum256(data)
	domainDigest := sha256.Sum256(domainBytes)
	keyDigest := sha256.Sum256(publicKey)
	metadata = SignatureMetadata{
		Type: "ed25519-snyfer-exact-list", Version: envelope.Version,
		BuiltAt: builtAt.UTC(), VerifiedAt: now,
		KeySHA256: hex.EncodeToString(keyDigest[:]),
		EnvelopeSHA256: hex.EncodeToString(envelopeDigest[:]),
		DomainsSHA256: hex.EncodeToString(domainDigest[:]),
	}
	return domainBytes, metadata, nil
}


// validateCachedSignedSourceIntegrity reopens the immutable raw envelope and
// verifies its Ed25519 signature again before cached data is trusted. Persisted
// hashes and metadata are consistency checks, not substitutes for the signature.
func validateCachedSignedSourceIntegrity(root string, source config.Source, state SourceState) error {
	if err := ValidateSourceStateTrust(source, state); err != nil {
		return err
	}
	if source.Signature == nil {
		return nil
	}
	if state.Verification == nil {
		return fmt.Errorf("cached signed source has no verification metadata")
	}
	stamp := state.UpdatedAt.UTC().Format("20060102T150405.000000000Z")
	dataPath := filepath.Join(root, "snapshots", "raw", source.ID,
		stamp+"-"+state.RawSHA256[:12]+".txt")
	raw, err := os.ReadFile(dataPath)
	if err != nil {
		return fmt.Errorf("read cached signed source envelope: %w", err)
	}
	digest := sha256.Sum256(raw)
	if hex.EncodeToString(digest[:]) != state.RawSHA256 {
		return fmt.Errorf("cached signed source snapshot hash mismatch")
	}

	// Verify authenticity at the signed build timestamp so an old but authentic
	// baseline can still be compared against a newly fetched version. Fallback
	// freshness is checked separately against the current clock.
	_, verified, err := verifySourceSignature(source.Signature.Type, raw,
		source.Signature.PublicKey, 30*24*time.Hour, state.Verification.BuiltAt)
	if err != nil {
		return fmt.Errorf("reverify cached signed source envelope: %w", err)
	}
	stored := state.Verification
	if stored.VerifiedAt.Before(state.UpdatedAt.Add(-5*time.Minute)) ||
		stored.VerifiedAt.After(state.UpdatedAt.Add(5*time.Minute)) {
		return fmt.Errorf("cached source verification timestamp does not match snapshot download time")
	}
	if verified.Type != stored.Type || verified.Version != stored.Version ||
		!verified.BuiltAt.Equal(stored.BuiltAt) || verified.KeySHA256 != stored.KeySHA256 ||
		verified.EnvelopeSHA256 != stored.EnvelopeSHA256 || verified.DomainsSHA256 != stored.DomainsSHA256 {
		return fmt.Errorf("cached signed source verification metadata does not match the signed envelope")
	}
	verifier, ok := signatureVerifiers[stored.Type]
	if !ok || !verifier.ValidatePayload(*stored, state.RawSHA256, state.Parsed) {
		return fmt.Errorf("cached signed source parsed payload does not match verified envelope")
	}
	return nil
}


// ErrCachedSourceStale indicates that a cryptographically valid signed source
// has exceeded the freshness window configured by its current source policy.
var ErrCachedSourceStale = errors.New("cached signed source is stale")

// ValidateCachedSourceState verifies trust configuration, the immutable raw
// envelope, its Ed25519 signature, parsed-payload binding and max_age before a
// persisted state may be consumed by build or update workflows.
func ValidateCachedSourceState(root string, source config.Source, state SourceState, now time.Time) error {
	if err := validateCachedSignedSourceIntegrity(root, source, state); err != nil {
		return err
	}
	if err := validateCachedSourceFreshness(source, state, now); err != nil {
		return err
	}
	return nil
}
