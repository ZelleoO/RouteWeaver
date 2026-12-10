# Windows update-helper self-update design

Status: engineering design; implementation is not yet complete or accepted.

## Problem

The Windows release archive contains both `routeweaver.exe` and `routeweaver-update-helper.exe`. The current CLI self-update extracts and stages only the CLI executable. An installation therefore continues to use the helper version installed before the update. A future helper protocol/security fix cannot reach an existing installation through the normal self-update path.

The helper cannot replace its own running executable on Windows. The implementation must use a separate process and must not attempt to rename or overwrite the image currently mapped by the running helper.

## Proposed handoff

Keep the existing verified archive as the trust boundary: the production CLI downloads the platform archive, verifies its exact SHA-256 and GitHub Sigstore/SLSA provenance, then extracts both expected Windows executables from that same verified archive.

1. Validate both archive entries with the existing strict extraction rules. Require exactly one CLI executable and exactly one helper executable for the selected version/architecture. Reject missing, duplicate, unexpected, oversized, symlink, or path-traversal entries.
2. Stage both binaries in the installation directory using unique temporary names. Flush and close both files before launching the installed helper. Compute and pass independent SHA-256 digests for the staged CLI and staged helper.
3. The installed helper validates the target/helper/staged paths, regular-file properties, expected backup state, both digests, and same-directory constraints before changing either installed executable. It signals readiness to the CLI parent and waits for that parent to exit, as it does today.
4. After the CLI exits, the installed helper launches the staged new helper as a temporary bootstrap process, passing the installed-helper PID, both staged paths and digests, CLI target, backup, result path, and a bounded protocol/version marker. It then exits without replacing either installed executable.
5. The staged new helper waits for the old helper process to exit. It must not trust the old helper's successful validation alone: independently re-check both staged files and both SHA-256 digests, canonical paths, same-directory constraints, target files, and backup preconditions.
6. Because the new helper is running from its staged image, it must not try to move/delete that running image. It copies its own executable bytes to a second unique adjacent temporary file, flushes it, verifies that copy against the expected helper digest, then atomically replaces the installed helper from that non-running copy. The staged CLI is then atomically moved into place using the existing backup/recovery rules.
7. Write one structured terminal result only after both replacements have reached a consistent success state. On failure, preserve the old helper and a recoverable CLI image; never report success for a partial update. Clean readiness markers and temporary files where safe, retaining recovery artifacts when cleanup would destroy evidence or a recoverable image.

## Required invariants

- Provenance is verified once by the production CLI against the complete release archive before extraction. Per-file SHA-256 values bind each staged executable to that verified archive; the helper does not claim independent Sigstore/SLSA verification.
- No installed executable is modified until both staged executables pass all validation.
- The currently running helper is never overwritten or renamed.
- The staged new helper is never renamed/deleted while it is the active process image; use a verified second copy for the installed helper.
- A failure at any phase must leave either the old working installation intact or an explicit recoverable state with both prior executable images preserved.
- Never silently downgrade the helper protocol. A helper that does not understand the required handoff protocol must fail before changing the CLI.
- Use exclusive file creation for staging, backups, result files, and temporary helper copies. Reject symlinks/reparse points and unexpected pre-existing artifacts. Windows-specific reparse-point checks must be explicit, not inferred only from Go's generic mode bits.
- The result protocol must identify the phase and action, but must not claim atomic two-file replacement if the filesystem cannot guarantee it. Document the recoverable intermediate states.
- Preserve backwards compatibility for existing CLI-to-helper arguments until the new handoff is deployed. The CLI must detect an old helper and fail with a clear instruction rather than attempt a partially supported update.

## Failure and recovery matrix

| Failure point | Required behavior |
| --- | --- |
| Archive extraction or provenance failure | No staging or installation change |
| Either staged file fails validation/digest | No installed file or backup changes |
| Old helper cannot start bootstrap | Old CLI/helper remain intact; report failure |
| Bootstrap fails before helper replacement | Old helper/CLI remain intact |
| Helper replacement succeeds but CLI replacement fails | Restore old helper from a verified recovery copy; keep old CLI and staged files for diagnosis |
| CLI replacement succeeds but result write fails | Preserve old CLI backup and helper recovery copy; next invocation must detect ambiguous state, not repeat blindly |
| Interrupted process/reboot | On next invocation, inspect journal/markers and recover deterministically; never infer success from file presence alone |

## Test plan

Add Windows-native process-level tests that run the production CLI/helper binaries and assert hashes, versions, result JSON, readiness cleanup, and recoverable artifacts for:

- successful CLI + helper update from a single synthetic verified release payload;
- helper binary actually changes version and the new helper is used on the next update;
- bad CLI digest and bad helper digest independently;
- missing/duplicate helper archive entry and malformed archive paths;
- old installed helper protocol version;
- failure to launch staged helper;
- failure between helper replacement and CLI replacement;
- failure writing final result;
- process interruption at each journaled phase, followed by deterministic recovery;
- rollback after a successful two-binary update restores both CLI and helper, not just the CLI;
- rollback integrity mismatch preserves both known-good images.

Run the Windows lifecycle suite on native Windows CI. Cross-compilation or fake filesystem tests are not sufficient evidence for Windows executable locking/rename behavior.

## Open design decision

The current CLI rollback model stores one `routeweaver.exe.previous` file. A two-binary update requires a versioned transaction record and paired backups (CLI + helper), with an explicit rollback operation that restores the pair. Do not extend the existing single-file rollback by overwriting the helper without a transaction journal and paired recovery tests.

## Current limitations

This document is a design proposal, not implementation evidence. Until the implementation and native Windows process tests pass, self-update continues to update only `routeweaver.exe`; users must replace the full release archive manually to update the helper. No Release/tag is to be created solely to test this work, and no production deployment is authorized by this design.
