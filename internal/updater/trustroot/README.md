# GitHub attestation TUF bootstrap root

`github-tuf-root.json` is copied without modification from the GitHub CLI repository:

- Upstream repository: https://github.com/cli/cli
- Source path: `pkg/cmd/attestation/verification/embed/tuf-repo.github.com/root.json`
- Source commit: `43d670fd5b2717acf0f6c4069fc15ae9da4e46f9`
- TUF mirror: `https://tuf-repo.github.com`

This is the bootstrap root for GitHub's dedicated artifact-attestation trust domain. It is not the Sigstore public-good root. The embedded file is a TUF trust anchor used to verify the root-rotation chain; the updater then obtains the current `trusted_root.json` target from the GitHub TUF repository and verifies RFC 3161 signed timestamps.

The bootstrap metadata may have an old expiry date by design: TUF root rotation is performed through sequentially signed root metadata. Do not edit the embedded root manually or replace it with a root from the public-good Sigstore repository. Update it only from a reviewed upstream GitHub CLI release/source and verify the TUF root-rotation path before accepting the change.

The GitHub CLI repository is licensed under Apache-2.0. This file is retained as a public cryptographic trust anchor with exact source attribution.
