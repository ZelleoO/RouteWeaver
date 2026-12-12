# Verified Ubuntu bootstrap

> Status: implementation milestone in review. This installs only the RouteWeaver CLI; it does not configure routing or modify 3x-ui/Xray.

## Supported target

- Ubuntu 24.04 LTS
- Linux amd64 and arm64
- systemd as PID 1
- `systemctl` and `ss` available
- root privileges for the default installation location

## Development check

```bash
go run ./cmd/routeweaver-installer check
```

This is read-only and emits machine-readable host compatibility data.

## First install

Build the installer helper from source for this development milestone, then run:

```bash
sudo ./routeweaver-installer bootstrap
```

The default target is `/usr/local/bin/routeweaver`. An alternate absolute destination may be supplied. The parent directory must already exist and every directory component must be a real directory, not a symlink.

Bootstrap:
1. Repeats the Ubuntu/systemd preflight.
2. Resolves the latest stable GitHub Release for the exact Linux architecture.
3. Accepts only the expected archive and checksum asset URLs for that repository and tag.
4. Downloads bounded assets, checks exact size and SHA-256SUMS entry.
5. Verifies GitHub Sigstore build provenance against the pinned RouteWeaver release workflow, repository identity, tag and source commit.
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
- Only after this, add actual 3x-ui discovery and guided routing setup.

A source-built helper in this development milestone is not the final one-command end-user experience. A later signed/self-verifying bootstrap launcher or installer artifact is needed so the user does not need Go.
