# Ubuntu installation and first-run deployment

> **Status: acceptance specification; installer is not yet implemented.** The current `setup-3xui` command performs read-only discovery and compatibility inspection only. Do not follow this document as an executable installation guide until a stable RouteWeaver release explicitly marks the Ubuntu installer as available.

## Product promise

The target is a guided, repeatable installation on a supported Ubuntu LTS host. An administrator should not need to install Go, compile source, locate Xray binaries, edit JSON, write systemd units, or manually copy GeoData.

The final user journey is intended to be:

1. Download and verify the official standalone RouteWeaver installer.
2. Run one documented installation command.
3. Review one concise deployment summary and confirm the live change.
4. RouteWeaver performs discovery, preparation, validation, guarded apply and post-apply checks; on any failed gate it restores the previous state.

The installer must never silently guess between multiple possible VPN outbounds, overwrite unknown user rules, or change DNS/firewall/AdGuard settings outside an explicitly supported plan.

## First supported target

Initial deployment acceptance is limited to:

- Ubuntu Server 24.04 LTS, amd64 and arm64.
- systemd as the service manager.
- Existing, supported 3x-ui 3.12.0 with a locally bound panel, or a separately validated standard Xray systemd installation.
- An already working DIRECT path and an already configured VPN outbound. RouteWeaver does not create VPN tunnels, accounts, credentials or exit servers.
- Existing DNS configuration is preserved. DNS policy generation/merge is a separate release gate.

Ubuntu 22.04/26.04 and other 3x-ui/Xray versions must be added only after their own clean-VM compatibility runs. Unsupported versions must fail with a clear explanation and no live changes.

## Required first-run stages

### 1. Verified bootstrap

- Download a prebuilt archive for the detected OS/architecture; never require Go or a source checkout.
- Verify the exact asset name, size, SHA-256 and GitHub build provenance before installation.
- Install to a standard executable path with restrictive, predictable permissions.
- Never execute a binary before verification; never replace an existing binary silently.
- Support explicit version pinning and safe rollback.

### 2. Read-only host discovery

Collect only what is needed and never print secrets:

- Ubuntu release, architecture, systemd availability and required base utilities.
- 3x-ui service state, executable path, panel bind/port and actual panel API endpoint.
- Xray executable, running process identity, asset directory and service ownership.
- Existing inbounds, outbounds, routing rules and DNS presence through supported interfaces.
- Existing VPN and DIRECT candidates, including ambiguity and unsupported protocols.

Do not expose panel WebBasePath, API tokens, UUIDs, client credentials, private keys or full Xray config in terminal output or logs. Credentials are entered through hidden input or a protected OS credential mechanism, never command-line arguments.

### 3. Compatibility and policy plan

- Detect the DIRECT outbound and the already configured VPN outbound. If more than one candidate exists, ask the administrator to choose; if none exists, stop.
- Preserve all supported existing inbounds, outbounds, DNS, balancers, routing metadata and user rules.
- Merge only when rule precedence and semantics are understood. Unknown or conflicting rules are a blocker, not something to delete or reorder automatically.
- Keep the agreed routing order and explicit DIRECT default. BLOCK rules remain distinct from the lists routed through VPN.
- Do not replace stock `geosite.dat` or `geoip.dat`; install only immutable, content-addressed RouteWeaver resources.
- Do not alter AdGuard Home, resolver settings, firewall, listening ports or public panel exposure.

### 4. Prepare, validate and apply

- Verify routing-data bundle, manifest, hashes, source policy and compatibility.
- Generate a private preview from the live template without writing to the panel.
- Validate the complete resulting configuration with the exact Xray binary used by the service.
- Verify every referenced GeoData file and category through the panel API.
- Create a protected backup of the complete prior state before mutation.
- Apply under an exclusive lock with a durable transaction journal.
- Verify read-after-write, runtime health and explicit route assertions.
- Automatically restore the exact previous state if any pre-commit verification fails.
- Keep backups until the administrator has completed the final acceptance checks; never garbage-collect rollback material automatically.

### 5. Idempotence and recovery

A second run with no policy changes must be a no-op. Interrupted installation must be recoverable without guessing or manually editing transaction files. The installer must distinguish an active concurrent process from a stale lock and refuse unsafe cleanup.

The system must survive reboot without replacing the existing service unit or weakening its sandboxing, capabilities, user/group or filesystem protections.

## Mandatory clean-VM acceptance matrix

| Scenario | Required result |
| --- | --- |
| Clean Ubuntu 24.04 amd64 | Install and configure using the documented guided flow |
| Clean Ubuntu 24.04 arm64 | Same behavior on native arm64 |
| Existing supported 3x-ui | Auto-discover panel and Xray paths without manual path entry |
| API token absent | Secure hidden prompt; no token in process arguments or logs |
| Multiple VPN outbounds | Ask once for explicit selection; do not guess |
| No VPN outbound | Stop before any write |
| Existing unknown routing rule | Stop safely and preserve the original config |
| Existing DNS/AdGuard | Preserve byte-for-byte; no DNS mutation |
| Stock GeoData | Remains byte-for-byte unchanged |
| Re-run after success | Idempotent no-op |
| Invalid data/signature/config | Reject before live apply |
| Process interruption at each transaction phase | Deterministic recovery or verified rollback |
| Reboot after success | Existing service starts with the intended validated config |
| Route assertions fail | Restore previous panel/config state |
| Direct/VPN/Block | Correct decisions in the active router |
| DNS/IPv4/IPv6/QUIC | Separate explicit acceptance; no inference from routeTest alone |

## Current implementation gaps

- `setup-3xui` currently discovers a local loopback panel and reads its template in read-only mode; it is not an installer.
- 3x-ui API access currently requires an API token.
- The 3x-ui preview adapter intentionally rejects unmanaged routing rules; safe merge/preservation for arbitrary user rules is not implemented.
- Automatic Xray process/asset-directory discovery from the running service is not yet complete.
- The final one-command bootstrap, guided install orchestration, clean Ubuntu VM matrix, idempotent first-run, reboot and interrupted-install E2E are not implemented.
- DNS policy merge, real external egress, DNS leak, IPv6 and QUIC acceptance remain separate blockers.

## Development safety boundary

All installer development and deployment acceptance must use disposable Ubuntu VMs and isolated 3x-ui/Xray instances. Do not use the owner's production VPS, live 3x-ui, VPN, AdGuard, DNS, firewall or systemd services. No production apply, Release/tag or merge is implied by this specification.

A milestone may be marked complete only with exact commit SHA, workflow run links and scenario-level evidence recorded in Testing & QA and Agent Handoff.
