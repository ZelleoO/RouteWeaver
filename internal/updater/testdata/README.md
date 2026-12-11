# Sigstore verification fixtures

These immutable fixtures are copied from the upstream `sigstore/sigstore-go` repository at tag `v1.4.0`:

- `sigstore-public-good-bundle.json` — `examples/bundle-provenance.json`
- `sigstore-public-good-root.json` — `examples/trusted-root-public-good.json`

Upstream: https://github.com/sigstore/sigstore-go/tree/v1.4.0/examples

They are used only to test Sigstore bundle parsing and cryptographic verification against the public-good trust root. The fixture attestation is historical and uses SLSA provenance v0.2 with a SHA-512 subject; it does not represent RouteWeaver's release workflow and is not accepted by the RouteWeaver production policy. The test explicitly pins its upstream fixture identity and digest.

The upstream project is Apache-2.0 licensed; these test fixtures are retained with source attribution for test purposes.

- `github-provenance-bundle-v0.3.json` — `cli/cli/pkg/cmd/attestation/test/data/github_provenance_demo-0.0.12-py3-none-any-bundle.jsonl`
The GitHub-specific trusted root is not vendored as a static test fixture. The integration test loads the current target from GitHub's dedicated TUF repository using the embedded bootstrap root in `internal/updater/trustroot/github-tuf-root.json`.

Upstream GitHub CLI fixture source: https://github.com/cli/cli/tree/43d670fd5b2717acf0f6c4069fc15ae9da4e46f9/pkg/cmd/attestation/test/data

The GitHub CLI fixture is a real Sigstore bundle v0.3 with an in-toto Statement v1 and SLSA provenance v1 predicate. Its subject digest is SHA-256. The integration test verifies it against the live GitHub TUF trusted root and RFC 3161 timestamp authority; it is not a RouteWeaver release or trusted RouteWeaver signer.
