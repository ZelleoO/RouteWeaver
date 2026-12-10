# Windows update-helper self-update design

Status: engineering design; implementation is not yet complete or accepted.

## Problem

The Windows release archive contains both `routeweaver.exe` and `routeweaver-update-helper.exe`. The current CLI self-update extracts and stages only the CLI executable. An installation therefore continues to use the helper version installed before the update. A future helper protocol/security fix cannot reach an existing installation through the normal self-update path.

The helper cannot replace its own running executable on Windows. The implementation must use a separate process and must not attempt to rename or overwrite the image currently mapped by the running helper.

## Compatibility correction: launch the staged helper directly

The first design revision proposed that the installed helper launch the staged new helper. That is not backwards-compatible: the helper already installed on users' machines implements only the current argument protocol and cannot be assumed to understand a future bootstrap protocol.

The production CLI must instead launch the **new helper extracted from the provenance-verified archive**. The staged helper is already a separate process and can wait for the CLI to exit. This removes any dependency on the installed helper understanding a new protocol and allows the first upgraded CLI to refresh an old helper.

The rollback path must use the same principle: stage the paired previous CLI and previous helper from the transaction's verified local backups, then launch the staged previous helper as the rollback worker. Do not rely on the currently installed helper to replace itself.

## Proposed handoff

Keep the existing verified archive as the trust boundary: the production CLI downloads the platform archive, verifies its exact SHA-256 and GitHub Sigstore/SLSA provenance, then extracts both expected Windows executables from that same verified archive.

1. Validate both archive entries with strict extraction rules. Require exactly one CLI executable and exactly one helper executable for the selected version/architecture. Reject missing, duplicate, unexpected, oversized, symlink, reparse-point, or path-traversal entries.
2. Stage both binaries in the installation directory using unique temporary names. Flush and close both files before launching the staged helper. Compute and pass independent SHA-256 digests for the staged CLI and staged helper. The helper is launched from its staged path, not from the installed helper path.
3. The staged helper validates the CLI target, installed helper target, both staged paths, regular-file/reparse-point properties, backup state, both digests, same-directory constraints, and transaction paths before changing either installed executable. It creates the readiness marker and waits for the CLI parent to exit.
4. After the CLI exits, the staged helper revalidates the staged CLI and helper digests and all paths. Because it is running from the staged helper image, it must not try to move/delete that running image. It copies its own executable bytes to a second unique adjacent temporary file, flushes it, verifies that copy against the expected helper digest, then uses that non-running copy to replace the installed helper.
5. Preserve both prior installed executable images before either replacement. Use exclusive paired backups and a durable transaction journal with explicit phases. Install the CLI from its staged file only after the helper replacement succeeds. Write one structured terminal result only after both replacements reach a consistent success state.
6. If CLI replacement fails after helper replacement, restore the previous helper from its paired backup and preserve all recovery artifacts. If a process or machine stops between phases, the next CLI invocation must inspect the journal and recover deterministically; it must never infer success from file presence alone.
7. For rollback, validate the journal and both previous-image backups, stage both backup images, and launch the staged previous helper as a separate rollback worker. It waits for the current CLI parent to exit, preserves the current pair as failed/recovery images, then restores the previous helper and CLI as one journaled transaction. A rollback must not consume the only known-good recovery copy until both restores and the terminal result are durable.

## Required invariants

- Provenance is verified once by the production CLI against the complete release archive before extraction. Per-file SHA-256 values bind each staged executable to that verified archive; the helper does not claim independent Sigstore/SLSA verification.
- The installed helper's old protocol is never used as a prerequisite for self-update. The staged helper from the verified archive is the worker.
- No installed executable is modified until both staged executables pass all validation.
- The currently running helper is never overwritten or renamed.
- The staged new helper is never renamed/deleted while it is the active process image; use a verified second copy for the installed helper.
- A failure at any phase must leave either the old working installation intact or an explicit recoverable state with both prior executable images preserved.
- Never silently downgrade the helper protocol. The CLI/helper transaction protocol must be versioned and validated before any file mutation.
- Use exclusive file creation for staging, backups, result files, journal updates, and temporary helper copies. Reject symlinks/reparse points and unexpected pre-existing artifacts. Windows-specific reparse-point checks must be explicit, not inferred only from Go's generic mode bits.
- The result protocol must identify the phase and action, but must not claim atomic two-file replacement if the filesystem cannot guarantee it. Document recoverable intermediate states.
- Existing CLI installations that do not contain a helper may be upgraded only through the verified archive's staged helper path; do not silently fall back to an unverified executable or a partial CLI-only update.

## Failure and recovery matrix

| Failure point | Required behavior |
| --- | --- |
| Archive extraction or provenance failure | No staging or installation change |
| Either staged file fails validation/digest | No installed file or backup changes |
| Staged helper cannot start or signal readiness | Old CLI/helper remain intact; report failure |
| Parent CLI exits but staged helper fails before first mutation | Old CLI/helper remain intact |
| Helper replacement succeeds but CLI replacement fails | Restore old helper from a verified recovery copy; keep old CLI and staged files for diagnosis |
| CLI replacement succeeds but result write fails | Preserve old CLI/helper backups and journal; next invocation detects ambiguous state, not repeat blindly |
| Interrupted process/reboot | On next invocation, inspect journal/markers and recover deterministically; never infer success from file presence alone |
| Paired rollback fails at either replacement | Restore or retain a clearly journaled recoverable pair; never consume the only previous-image backups |
| Rollback integrity mismatch | Do not replace either installed file; preserve both known-good images |

## Test plan

Add Windows-native process-level tests that run the production CLI and staged helper binaries and assert hashes, versions, result JSON, readiness cleanup, journal transitions, and recoverable artifacts for:

- successful CLI + helper update from a single synthetic verified release payload;
- helper binary actually changes version and the new installed helper is used on the next update;
- first update from an installation whose existing helper is an older protocol version;
- bad CLI digest and bad helper digest independently;
- missing/duplicate CLI or helper archive entry and malformed archive paths;
- staged helper launch failure and readiness timeout;
- failure between helper replacement and CLI replacement, including restoration of the old helper;
- failure writing final result;
- process interruption at each journaled phase, followed by deterministic recovery;
- rollback after a successful two-binary update restores both CLI and helper, not just the CLI;
- rollback integrity mismatch preserves both known-good images.

Run the Windows lifecycle suite on native Windows CI. Cross-compilation or fake filesystem tests are not sufficient evidence for Windows executable locking/rename behavior.

## Current limitations

This document is a design proposal, not implementation evidence. Until the implementation and native Windows process tests pass, self-update continues to update only `routeweaver.exe`; users must replace the full release archive manually to update the helper. No Release/tag is to be created solely to test this work, and no production deployment is authorized by this design.
