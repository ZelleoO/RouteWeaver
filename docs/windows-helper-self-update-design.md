# Windows update-helper self-update design

Status: implemented on the integration branch; native Windows crash matrix and published Windows amd64 acceptance on a clean GitHub-hosted runner passed. Independent security review, user-hardware acceptance and other OS/architectures remain open. Not production-approved.

## Problem

Original gap (now closed on this integration branch): the Windows release archive already contained both `routeweaver.exe` and `routeweaver-update-helper.exe`, but the initial self-update implementation staged only the CLI. Existing installations therefore retained an old helper. The paired updater described below now extracts, verifies and installs both executables as one recoverable transaction. A legacy installation without a helper can acquire the pair from the provenance-verified archive; rolling back that first paired install restores the explicit CLI-only state.

The helper cannot replace its own running executable on Windows. The implementation must use a separate process and must not attempt to rename or overwrite the image currently mapped by the running helper.

## Compatibility correction: launch the staged helper directly

The first design revision proposed that the installed helper launch the staged new helper. That is not backwards-compatible: the helper already installed on users' machines implements only the current argument protocol and cannot be assumed to understand a future bootstrap protocol.

The production CLI must instead launch the **new helper extracted from the provenance-verified archive**. The staged helper is already a separate process and can wait for the CLI to exit. This removes any dependency on the installed helper understanding a new protocol and allows the first upgraded CLI to refresh an old helper.

Rollback uses the same staged-worker principle, with one explicit migration case. If a previous-helper backup exists, stage the paired previous CLI and helper from verified local backups and launch the staged previous helper. If no previous-helper backup exists because the prior installation was CLI-only, encode the desired absent helper with the all-zero `helper_new` digest; launch the currently installed, verified v2 helper as the worker, preserve its current image as the failed snapshot, durably record `remove_helper`, remove the installed helper only after digest verification, then restore the previous CLI and verify that the helper target is absent. Never synthesize a helper backup or treat an unexpected file as an absent helper.

## Implemented handoff

Keep the existing verified archive as the trust boundary: the production CLI downloads the platform archive, verifies its exact SHA-256 and GitHub Sigstore/SLSA provenance, then extracts both expected Windows executables from that same verified archive.

1. Validate both archive entries with strict extraction rules. Require exactly one CLI executable and exactly one helper executable for the selected version/architecture. Reject missing, duplicate, unexpected, oversized, symlink, reparse-point, or path-traversal entries.
2. Stage both binaries in the installation directory using unique temporary names. Flush and close both files before launching the staged helper. Compute and pass independent SHA-256 digests for the staged CLI and staged helper. The helper is launched from its staged path, not from the installed helper path.
3. The staged helper validates the CLI target, installed helper target, both staged paths, regular-file/reparse-point properties, backup state, both digests, same-directory constraints, and transaction paths before changing either installed executable. It creates the readiness marker and waits for the CLI parent to exit.
4. After the CLI exits, the staged helper revalidates the staged CLI and helper digests and all paths. Because it is running from the staged helper image, it must not try to move/delete that running image. It copies its own executable bytes to a second unique adjacent temporary file, flushes it, verifies that copy against the expected helper digest, then uses that non-running copy to replace the installed helper.
5. Preserve both prior installed executable images before either replacement. Use exclusive paired backups and a durable transaction journal with explicit phases. Install the CLI from its staged file only after the helper replacement succeeds. Write one structured terminal result only after both replacements reach a consistent success state.
6. If CLI replacement fails after helper replacement, restore the previous helper from its paired backup and preserve all recovery artifacts. If a process or machine stops between phases, the next CLI invocation must inspect the journal and recover deterministically; it must never infer success from file presence alone.
7. For rollback, validate the journal and CLI backup. When a previous-helper backup exists, stage it and launch that staged previous helper as a separate worker; when the prior installation was CLI-only, launch the current verified v2 helper as the worker and represent the desired helper absence with the all-zero digest. After the CLI parent exits, preserve the current CLI/helper as failed snapshots. For the legacy case, persist `remove_helper` before deleting the current helper, verify the helper is absent, then restore the previous CLI. Keep recovery snapshots until the terminal result is durable; cleanup remains separate and idempotent.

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
| Paired rollback fails during helper restore/removal or CLI restore | Restore or retain a clearly journaled recoverable state; never consume the only previous-image backups |
| Rollback integrity mismatch | Do not replace either installed file; preserve both known-good images |

## Test plan

Windows-native process-level tests now run the production CLI and staged helper binaries and assert hashes, versions, result JSON, readiness cleanup, journal transitions, and recoverable artifacts for:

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
- first paired install from a CLI-only directory can be rolled back to CLI-only state, with no helper target or fabricated helper backup;
- crash recovery before and after the durable `remove_helper` operation, including interruption after helper deletion but before phase advancement;
- unexpected helper digest prevents removal and preserves the file;
- rollback integrity mismatch preserves both known-good images.

Run the Windows lifecycle suite on native Windows CI. Cross-compilation or fake filesystem tests are not sufficient evidence for Windows executable locking/rename behavior.

## Current limitations

The paired CLI/helper updater and its native Windows process tests are implemented on the integration branch. CI run [48726561812](https://github.com/ZelleoO/RouteWeaver/actions/runs/48726561812) passed the native Windows crash matrix. Published acceptance run [48745697955](https://github.com/ZelleoO/RouteWeaver/actions/runs/48745697955) and repeat branch-push run [48748527361](https://github.com/ZelleoO/RouteWeaver/actions/runs/48748527361) downloaded immutable RC.2 and RC.4 Windows amd64 archives, verified exact `SHA256SUMS` entries and GitHub attestations, installed the production CLI/Helper pair on a clean GitHub-hosted Windows runner, retained both backups, ran production `rollback-self-update`, restored the exact prior pair and consumed both backups. Run 48748527361 also passed full Go tests, vet, updater smoke and the paired install/rollback/legacy crash matrix on Linux and Windows. Strict journal-intent hardening head `6cb64298...` passed Linux and native Windows in [run 48748975626](https://github.com/ZelleoO/RouteWeaver/actions/runs/48748975626). Documentation synchronization head `d41e33c...` passed Linux and native Windows in [run 48749505135](https://github.com/ZelleoO/RouteWeaver/actions/runs/48749505135). This does not replace independent security review, user-hardware Windows 10/11 acceptance, other Windows architectures or published-archive lifecycle tests on Linux/macOS. Older CLI builds that do not contain the paired updater still require a one-time full-archive installation to acquire the new CLI/helper pair. No merge or production deployment is authorized by this document.


## Transaction journal contract (implementation gate)

The journal is the source of truth for recovery. File presence alone is never a phase indicator. The implementation must use a versioned, strictly decoded JSON record with unknown-field rejection and bounded size.

Minimum record:

```json
{
  "schema_version": 1,
  "protocol_version": 2,
  "transaction_id": "random-128-bit-hex",
  "action": "install",
  "phase": "prepared",
  "created_utc": "RFC3339 timestamp",
  "paths": {
    "cli_target": "absolute path",
    "helper_target": "absolute path",
    "cli_stage": "absolute path",
    "helper_stage": "absolute path",
    "helper_self_copy": "absolute path",
    "cli_backup": "absolute path",
    "helper_backup": "absolute path",
    "cli_failed": "absolute path",
    "helper_failed": "absolute path"
  },
  "sha256": {
    "cli_new": "64 lowercase hex",
    "helper_new": "64 lowercase hex; all-zero only when rollback restores a CLI-only installation",
    "cli_previous": "64 lowercase hex",
    "helper_previous": "64 lowercase hex; all-zero only for first install without a previous helper"
  }
}
```

All paths must be absolute, in the same validated installation directory, and match the transaction's deterministic filename policy. The all-zero digest is a state sentinel, not a file digest: `helper_previous` may be zero only for a first install with no prior helper; `helper_new` may be zero only for rollback to a legacy CLI-only state. In the latter case, `helper_worker` must still match the current installed helper digest. A journal with a different schema/protocol version, invalid digest, duplicate/aliased path, reparse-point path, unexpected phase, or inconsistent action must fail closed and remain available for diagnosis. Do not silently delete or overwrite an unrecognized journal.

### Allowed phase transitions

Install:
`prepared -> parent_exited -> helper_self_copy_verified -> backups_durable -> helper_replaced -> cli_replaced -> committed`

Rollback:
`rollback_prepared -> parent_exited -> failed_pair_durable -> helper_restored -> cli_restored -> rollback_committed`

For a legacy CLI-only target, `failed_pair_durable:remove_helper` is the durable deletion intent. `helper_restored` means either the previous helper has been restored and verified, or the helper target has been removed and its absence verified.

Recovery may transition only from an explicitly recognized interrupted phase to either a verified old pair or a verified new pair. It must not skip a phase based on the apparent existence of a target file. Before each destructive operation, persist and flush the intent phase; after the operation, re-open and hash the resulting file, then persist the completion phase. The journal must distinguish "intent recorded, operation outcome unknown" from "operation verified complete".

### Recovery decision table

| Recorded phase | Required inspection | Safe action |
| --- | --- | --- |
| `prepared` / `parent_exited` | Both installed files still match previous hashes | Remove only transaction-owned staging files; close as aborted |
| `helper_self_copy_verified` | Previous installed pair intact; self-copy matches new helper hash | Continue only after revalidating all paths and both staged hashes |
| `backups_durable` | Both backups match previous hashes | Continue helper replacement, or restore pair if any staged input is invalid |
| `helper_replaced` | Helper target matches new helper hash; CLI target and both backups match expected hashes | Continue CLI replacement; otherwise restore helper from verified backup |
| `cli_replaced` | Both targets match new hashes and both backups match previous hashes | Commit only after durable terminal result can be written |
| `failed_pair_durable:remove_helper` (legacy rollback) | Current helper matches `helper_previous`; failed-helper snapshot is durable | Remove only the digest-verified helper; if already absent, continue only with this durable intent |
| `helper_restored` (legacy rollback) | Helper target is absent; CLI target is still the failed/current image or is already restored | Restore CLI from the verified backup, then verify the CLI-only result |
| `committed` | Both installed targets match new hashes | Treat as completed; preserve backups for explicit rollback |
| Any mismatch / unknown phase | Preserve journal and every existing transaction artifact | Stop and require explicit operator recovery; never overwrite either target |

Rollback preserves the currently installed pair as failed images. If a previous helper exists, restore it first from a staged non-running copy; if the prior state had no helper, remove the current helper only after the durable `remove_helper` intent and digest check. Then restore the previous CLI and verify the resulting pair or CLI-only state. Previous-image backups are not consumed until the rollback terminal state and result are durable; cleanup is a separate, idempotent step.

### Durable rollback manifest

Each successful install retains `routeweaver.exe.previous.manifest.json` beside the previous CLI and Helper backups. Schema v1 records the transaction ID, SHA-256 of the previous CLI and Helper (the all-zero Helper digest is permitted only for an explicitly CLI-only previous installation), and SHA-256 of the installed CLI and Helper pair. The manifest is written before destructive replacement; when an older protocol-v2 CLI starts the transaction without a manifest, the staged v2 helper may derive it from the validated `prepared` journal before any destructive operation. It must not recreate a missing manifest after the transaction advances.

Before rollback, the CLI verifies both previous backups against the manifest and verifies that the currently installed pair still matches the recorded installed hashes. Missing, unexpected, malformed or mismatched backups/manifest fail closed; helper absence is never inferred merely from a missing backup. The helper validates the manifest against the reversed transaction journal and removes it only after rollback is committed. A committed cleanup retry permits an already-removed manifest. The manifest is an integrity record, not a cryptographic signature against a same-user attacker who can rewrite both the manifest and binaries.

### Durability and locking requirements

- Acquire an installation-scoped exclusive helper lock before mutating transaction state. The CLI must also hold a separate installation-scoped launch lock while clearing/observing the shared readiness marker and result file. A second CLI must fail fast while the first launch handshake is active; after acquiring the launch lock, it must recheck the helper transaction lock before touching shared handshake files.
- Keep the launch-lock file as a persistent zero-length coordination file; Windows byte-range lock ownership is released when the CLI closes its handle. Do not delete the file, because deleting/recreating a lock path can split concurrent processes across different file objects.
- After acquiring the launch lock, the CLI revalidates the full installation-directory ancestor chain before checking the helper lock or touching result/readiness files.
- Create journal and stage files with exclusive creation, restrictive permissions, and reparse-point checks before and after opening. Flush file contents before advancing the phase.
- Journal replacement must be atomic on Windows using a same-directory temporary file and a write-through replacement primitive; do not assume directory `fsync` semantics from Unix apply on Windows.
- Re-open and validate the journal after each replacement. A truncated, oversized, malformed, or replaced journal is a recovery error, not an empty transaction.
- Result JSON is terminal evidence only. A successful result is written only after both installed images and the committed journal phase have been re-read and hash-verified.
- Transaction-owned temporary names include the random transaction ID. Cleanup may remove only paths enumerated in the validated journal and only after their expected identity/hash has been checked.

These rules refine the implementation and test acceptance criteria; they do not change the current implementation status above.
