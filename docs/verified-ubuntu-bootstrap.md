# Verified Ubuntu bootstrap

> Status: implementation milestone in review. This installs only the RouteWeaver CLI; it does not configure routing or modify 3x-ui/Xray.

## Supported target

- Ubuntu 24.04 LTS
- Linux amd64 and arm64
- systemd as PID 1
- `systemctl` and `ss` available
- root privileges for the default installation location

## Published installer artifact

The tagged Release workflow builds a standalone `routeweaver-installer-linux-amd64` and `routeweaver-installer-linux-arm64` executable. They are separate Release assets, receive GitHub build-provenance attestations, and are included in `SHA256SUMS`. Native Linux runners execute the corresponding helper's version smoke test before publication.

The installer executable itself is not self-authenticating. Before running it, verify its GitHub attestation with GitHub CLI (`gh`) from the official GitHub apt repository. Do not use the older Ubuntu Universe package: Ubuntu 24.04 publishes gh 2.45.x, which predates `gh attestation verify` (introduced in 2.49.0). Require gh 2.102.0 or newer: this release fixes a security flaw where `--signer-workflow` was matched as a prefix instead of an exact identity. The install flow below uses `--cert-identity`, which requires the certificate SAN to match the complete workflow-and-tag URI. The official apt repository currently supplies newer patched versions.

The following single shell block installs the official signed GitHub CLI repository, checks the published keyring SHA-256, installs a sufficiently recent `gh`, downloads the correct helper, verifies that its attestation was signed by this repository's release workflow, and only then executes it:

```bash
set -euo pipefail
if ! command -v wget >/dev/null 2>&1; then
  sudo apt-get update
  sudo apt-get install -y wget
fi
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
wget -qO "$tmp/githubcli-archive-keyring.gpg" https://cli.github.com/packages/githubcli-archive-keyring.gpg
echo "6084d5d7bd8e288441e0e94fc6275570895da18e6751f70f057485dc2d1a811b  $tmp/githubcli-archive-keyring.gpg" | sha256sum --check
sudo install -D -m 0644 "$tmp/githubcli-archive-keyring.gpg" /etc/apt/keyrings/githubcli-archive-keyring.gpg
echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" | sudo tee /etc/apt/sources.list.d/github-cli.list >/dev/null
sudo apt-get update
sudo apt-get install -y gh
gh_version="$(gh version | awk 'NR == 1 {print $3}')"
if ! dpkg --compare-versions "$gh_version" ge 2.102.0; then
  echo "GitHub CLI >= 2.102.0 is required; found $gh_version" >&2
  exit 1
fi
tag="$(gh release view --repo ZelleoO/RouteWeaver --json tagName --jq .tagName)"
if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "Latest stable release has an unexpected tag: $tag" >&2
  exit 1
fi
arch="$(dpkg --print-architecture)"
case "$arch" in
  amd64|arm64) ;;
  *) echo "Unsupported architecture: $arch" >&2; exit 1 ;;
esac
asset="routeweaver-installer-linux-$arch"
gh release download "$tag" --repo ZelleoO/RouteWeaver --pattern "$asset" --dir "$tmp"
identity="https://github.com/ZelleoO/RouteWeaver/.github/workflows/release.yml@refs/tags/$tag"
gh attestation verify "$tmp/$asset" --repo ZelleoO/RouteWeaver --cert-identity "$identity"
chmod 0755 "$tmp/$asset"
sudo "$tmp/$asset" bootstrap
```

This uses the latest stable GitHub Release, not an RC prerelease. The GitHub CLI verifies the installer artifact's provenance against the exact release workflow certificate identity, including the selected stable tag, before it is executed. The download does not preserve Unix executable mode, so the verified file is explicitly set to mode 0755 first. The installer then independently verifies the selected RouteWeaver CLI archive's checksum and GitHub provenance before installing it. Do not remove either verification step or replace it with a checksum downloaded from the same unverified source.
## Development check

```bash
go run ./cmd/routeweaver-installer check
```

This is read-only and emits machine-readable host compatibility data. A release binary also supports `version` for native packaging smoke tests.

## First install behavior

The installation target is fixed at `/usr/local/bin/routeweaver`; the privileged first-install command does not accept a caller-selected path. Before any download or write, the installer verifies that every directory in the path is a real, non-symlink directory owned by root and not writable by group or other users. This keeps the path-based atomic publication inside a trusted system directory and prevents a writable custom destination from racing the privileged install.

Bootstrap:
1. Repeats the Ubuntu/systemd preflight.
2. Resolves the latest stable GitHub Release for the exact Linux architecture.
3. Accepts only the expected archive and checksum asset URLs for that repository and tag.
4. Downloads bounded assets, checks exact size and SHA256SUMS entry.
5. Verifies GitHub build provenance against the pinned RouteWeaver release workflow, repository identity, tag and source commit.
6. Extracts only the expected regular CLI binary from the archive.
7. Publishes it atomically without replacing an existing target. A concurrent file creation also fails safely.

Any network, checksum, provenance, archive or filesystem failure leaves the destination untouched. Existing binaries are never overwritten by bootstrap; use the established self-update workflow for updates.

## Explicit non-goals

- Does not install Go or compile RouteWeaver on the target host.
- Does not install, update, restart or reconfigure 3x-ui or Xray.
- Does not change inbounds, outbounds, routing rules, DNS, AdGuard Home, firewall, certificates or VPN credentials.
- Does not create a systemd service.
- Does not perform a routing apply.

## Remaining acceptance

- Clean Ubuntu 24.04 VM test with real published prerelease/stable assets and live GitHub provenance.
- Failure injection for missing release, wrong checksum, wrong provenance, malformed archive, pre-existing destination, symlink path and interrupted stage/publish.
- Verify executable mode and execution after installation on amd64 and arm64.
- Confirm GitHub CLI availability on a stock Ubuntu 24.04 installation and verify the exact user-facing command from a clean VM.
- Only after this, add actual 3x-ui discovery and guided routing setup.

The source-built-helper limitation is addressed by publishing the helper binaries with provenance. The final one-command flow is still not marked production-ready until the published Release and clean-VM acceptance gates pass.
