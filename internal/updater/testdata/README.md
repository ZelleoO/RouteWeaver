# Sigstore verification fixtures

These immutable fixtures are copied from the upstream `sigstore/sigstore-go` repository at tag `v1.4.0`:

- `sigstore-public-good-bundle.json` — `examples/bundle-provenance.json`
- `sigstore-public-good-root.json` — `examples/trusted-root-public-good.json`

Upstream: https://github.com/sigstore/sigstore-go/tree/v1.4.0/examples

They are used only to test Sigstore bundle parsing and cryptographic verification against the public-good trust root. The fixture attestation is historical and uses SLSA provenance v0.2 with a SHA-512 subject; it does not represent RouteWeaver's release workflow and is not accepted by the RouteWeaver production policy. The test explicitly pins its upstream fixture identity and digest.

The upstream project is Apache-2.0 licensed; these test fixtures are retained with source attribution for test purposes.
