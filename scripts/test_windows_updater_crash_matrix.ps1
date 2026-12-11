$ErrorActionPreference = "Stop"

# Process-level crash/recovery matrix for the paired Windows updater.
# Run from the repository root on Windows with the Go toolchain installed.
$root = Join-Path $env:TEMP ("routeweaver-updater-crash-matrix-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $root | Out-Null
$oldParent = Join-Path $root "old-parent.exe"
$newParent = Join-Path $root "new-parent.exe"
$helperOld = Join-Path $root "legacy-helper.exe"
$helperCrash = Join-Path $root "crash-helper.exe"

try {
    & go build -trimpath -ldflags "-X main.version=old" -o $oldParent ./cmd/routeweaver-updater-e2e-parent
    if ($LASTEXITCODE -ne 0) { throw "Could not build old parent image" }
    & go build -trimpath -ldflags "-X main.version=new" -o $newParent ./cmd/routeweaver-updater-e2e-parent
    if ($LASTEXITCODE -ne 0) { throw "Could not build new parent image" }
    & go build -trimpath -o $helperOld ./cmd/routeweaver-update-helper/testdata/legacy-helper
    if ($LASTEXITCODE -ne 0) { throw "Could not build legacy helper image" }
    & go build -trimpath -tags updater_e2e -ldflags "-X main.helperBuildID=crash-matrix" -o $helperCrash ./cmd/routeweaver-update-helper
    if ($LASTEXITCODE -ne 0) { throw "Could not build E2E crash helper" }

    # These are durable journal boundaries in the install state machine. A crash
    # after each boundary must be recoverable by a fresh helper process.
    $phases = @(
        "backups_durable", "backups_durable:replace_helper",
        "helper_replaced", "helper_replaced:replace_cli",
        "cli_replaced", "committed"
    )
    foreach ($phase in $phases) {
        $phaseParts = $phase -split ":", 2
        $expectedPhase = $phaseParts[0]
        $expectedPending = if ($phaseParts.Count -eq 2) { $phaseParts[1] } else { "" }
        $caseName = $phase.Replace(":", "-")
        $caseRoot = Join-Path $root $caseName
        New-Item -ItemType Directory -Path $caseRoot | Out-Null
        $target = Join-Path $caseRoot "routeweaver.exe"
        $helper = Join-Path $caseRoot "routeweaver-update-helper.exe"
        $stage = Join-Path $caseRoot "stage.exe"
        $journal = "$target.update-transaction.json"
        $result = "$target.update-result.json"
        $ready = "$target.update-ready"
        Copy-Item -LiteralPath $oldParent -Destination $target
        Copy-Item -LiteralPath $helperOld -Destination $helper
        Copy-Item -LiteralPath $newParent -Destination $stage

        $oldHelperEnv = $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER
        $oldCrashEnv = $env:ROUTEWEAVER_TEST_CRASH_PHASE
        $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER = $helperCrash
        $env:ROUTEWEAVER_TEST_CRASH_PHASE = $phase
        try {
            $parent = Start-Process -FilePath $target -ArgumentList ('--install "' + $stage + '"') -PassThru -Wait
        }
        finally {
            $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER = $oldHelperEnv
            $env:ROUTEWEAVER_TEST_CRASH_PHASE = $oldCrashEnv
        }
        if ($parent.ExitCode -ne 0) { throw "Parent failed for crash phase $phase (exit $($parent.ExitCode))" }

        $deadline = (Get-Date).AddSeconds(15)
        while (!(Test-Path -LiteralPath $journal) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 50 }
        if (!(Test-Path -LiteralPath $journal)) { throw "No journal remained after injected crash at $phase" }
        $state = Get-Content -LiteralPath $journal -Raw | ConvertFrom-Json
        if ($state.phase -ne $expectedPhase -or [string]$state.pending_operation -ne $expectedPending) {
            throw "Expected crash at $phase, journal is at $($state.phase):$($state.pending_operation)"
        }
        $worker = [string]$state.paths.helper_self_copy
        if (!(Test-Path -LiteralPath $worker)) { throw "Recovery worker missing after crash at $phase" }

        # Recovery waits for its parent to exit. Keep a disposable parent alive
        # until readiness is observed, then terminate it to release the worker.
        $waiter = Start-Process -FilePath $env:ComSpec -ArgumentList '/c','ping -n 60 127.0.0.1 > nul' -PassThru
        $args = @("transaction-v2", "install", [string]$waiter.Id, $journal, $result, $ready)
        $quoted = ($args | ForEach-Object { '"' + $_.Replace('"','""') + '"' }) -join " "
        $recovery = $null
        try {
            $recovery = Start-Process -FilePath $worker -ArgumentList $quoted -PassThru
            $readyDeadline = (Get-Date).AddSeconds(10)
            while (!(Test-Path -LiteralPath $ready) -and (Get-Date) -lt $readyDeadline) {
                if ($recovery.HasExited) { throw "Recovery worker exited early at $phase (exit $($recovery.ExitCode))" }
                Start-Sleep -Milliseconds 50
            }
            if (!(Test-Path -LiteralPath $ready)) { throw "Recovery worker did not signal readiness at $phase" }
            Stop-Process -Id $waiter.Id -Force
            $recovery.WaitForExit()
            if ($recovery.ExitCode -ne 0) { throw "Recovery failed at $phase (exit $($recovery.ExitCode))" }
        }
        finally {
            if ($waiter -and !$waiter.HasExited) { Stop-Process -Id $waiter.Id -Force -ErrorAction SilentlyContinue }
            if ($recovery -and !$recovery.HasExited) { Stop-Process -Id $recovery.Id -Force -ErrorAction SilentlyContinue }
        }

        $status = Get-Content -LiteralPath $result -Raw | ConvertFrom-Json
        if ($status.status -ne "success" -or $status.phase -ne "committed") {
            throw "Unexpected recovery result at ${phase}: $($status | ConvertTo-Json -Compress)"
        }
        if ((Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $newParent -Algorithm SHA256).Hash) {
            throw "CLI image mismatch after recovery at $phase"
        }
        if ((Get-FileHash -LiteralPath $helper -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $helperCrash -Algorithm SHA256).Hash) {
            throw "Helper image mismatch after recovery at $phase"
        }
        # A successful recovery must also finish disposable-artifact cleanup.
        # Previous-version backups are intentionally retained by install.
        $installArtifacts = @(
            $journal,
            $state.paths.cli_stage,
            $state.paths.helper_stage,
            $state.paths.helper_worker_stage,
            $state.paths.helper_self_copy
        )
        foreach ($artifact in $installArtifacts) {
            if (Test-Path -LiteralPath ([string]$artifact)) {
                if ([string]$artifact -eq [string]$state.paths.helper_self_copy) {
                    $expected = ([string]$state.sha256.helper_worker).ToLowerInvariant()
                    $actual = (Get-FileHash -LiteralPath ([string]$artifact) -Algorithm SHA256).Hash.ToLowerInvariant()
                    if ($actual -eq $expected -and !(Test-Path -LiteralPath $journal)) {
                        Write-Host "PASS: verified helper self-copy cleanup completed via Windows deferred-delete fallback"
                        continue
                    }
                }
                throw "Install recovery left an uncleaned disposable artifact after phase $phase - $artifact"
            }
        }
        if (!(Test-Path -LiteralPath "$target.previous") -or !(Test-Path -LiteralPath "$helper.previous")) {
            throw "Install recovery did not retain both previous-version backups after $phase"
        }
        Write-Host "PASS: crash after $phase recovered to the committed CLI/helper pair and completed cleanup"
    }

    # Rollback has its own state machine and must survive process loss while
    # restoring the previous CLI/helper pair. Build a fresh installed pair for
    # every durable rollback boundary so each case starts from identical state.
    $rollbackPhases = @(
        "failed_pair_durable", "failed_pair_durable:restore_helper",
        "helper_restored", "helper_restored:restore_cli",
        "cli_restored", "rollback_committed"
    )
    foreach ($phase in $rollbackPhases) {
        $phaseParts = $phase -split ":", 2
        $expectedPhase = $phaseParts[0]
        $expectedPending = if ($phaseParts.Count -eq 2) { $phaseParts[1] } else { "" }
        $caseName = $phase.Replace(":", "-")
        $caseRoot = Join-Path $root ("rollback-" + $caseName)
        New-Item -ItemType Directory -Path $caseRoot | Out-Null
        $target = Join-Path $caseRoot "routeweaver.exe"
        $helper = Join-Path $caseRoot "routeweaver-update-helper.exe"
        $stage = Join-Path $caseRoot "stage.exe"
        $journal = "$target.update-transaction.json"
        $result = "$target.update-result.json"
        $ready = "$target.update-ready"
        Copy-Item -LiteralPath $oldParent -Destination $target
        Copy-Item -LiteralPath $helperOld -Destination $helper
        Copy-Item -LiteralPath $newParent -Destination $stage

        # First complete a normal paired install, producing authenticated-by-hash
        # rollback backups and placing the E2E helper in the installed location.
        $oldNewHelperEnv = $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER
        $oldCrashEnv = $env:ROUTEWEAVER_TEST_CRASH_PHASE
        $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER = $helperCrash
        Remove-Item Env:ROUTEWEAVER_TEST_CRASH_PHASE -ErrorAction SilentlyContinue
        try {
            $installParent = Start-Process -FilePath $target -ArgumentList ('--install "' + $stage + '"') -PassThru -Wait
            if ($installParent.ExitCode -ne 0) { throw "Preparation install failed for rollback phase $phase" }
        }
        finally {
            $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER = $oldNewHelperEnv
            if ($null -eq $oldCrashEnv) { Remove-Item Env:ROUTEWEAVER_TEST_CRASH_PHASE -ErrorAction SilentlyContinue }
            else { $env:ROUTEWEAVER_TEST_CRASH_PHASE = $oldCrashEnv }
        }
        $cliBackup = "$target.previous"
        $helperBackup = "$helper.previous"
        if (!(Test-Path -LiteralPath $cliBackup) -or !(Test-Path -LiteralPath $helperBackup)) {
            throw "Preparation install did not retain both rollback backups for $phase"
        }
        if ((Get-FileHash -LiteralPath $helper -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $helperCrash -Algorithm SHA256).Hash) {
            throw "E2E helper was not installed before rollback crash test $phase"
        }

        # Crash the real rollback helper immediately after the selected durable
        # journal boundary, then recover with its verified self-copy.
        $env:ROUTEWEAVER_TEST_CRASH_PHASE = $phase
        try {
            $rollbackParent = Start-Process -FilePath $target -ArgumentList '--rollback' -PassThru -Wait
        }
        finally {
            if ($null -eq $oldCrashEnv) { Remove-Item Env:ROUTEWEAVER_TEST_CRASH_PHASE -ErrorAction SilentlyContinue }
            else { $env:ROUTEWEAVER_TEST_CRASH_PHASE = $oldCrashEnv }
        }
        if ($rollbackParent.ExitCode -ne 0) { throw "Rollback parent failed for crash phase $phase (exit $($rollbackParent.ExitCode))" }
        $deadline = (Get-Date).AddSeconds(15)
        while (!(Test-Path -LiteralPath $journal) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 50 }
        if (!(Test-Path -LiteralPath $journal)) { throw "No rollback journal remained after injected crash at $phase" }
        $state = Get-Content -LiteralPath $journal -Raw | ConvertFrom-Json
        if ($state.action -ne "rollback" -or $state.phase -ne $expectedPhase -or [string]$state.pending_operation -ne $expectedPending) {
            throw "Expected rollback crash at $phase, journal action/phase/pending is $($state.action)/$($state.phase)/$($state.pending_operation)"
        }
        $worker = [string]$state.paths.helper_self_copy
        if (!(Test-Path -LiteralPath $worker)) { throw "Rollback recovery worker missing after crash at $phase" }

        $waiter = Start-Process -FilePath $env:ComSpec -ArgumentList '/c','ping -n 60 127.0.0.1 > nul' -PassThru
        $args = @("transaction-v2", "rollback", [string]$waiter.Id, $journal, $result, $ready)
        $quoted = ($args | ForEach-Object { '"' + $_.Replace('"','""') + '"' }) -join " "
        $recovery = $null
        try {
            $recovery = Start-Process -FilePath $worker -ArgumentList $quoted -PassThru
            $readyDeadline = (Get-Date).AddSeconds(10)
            while (!(Test-Path -LiteralPath $ready) -and (Get-Date) -lt $readyDeadline) {
                if ($recovery.HasExited) { throw "Rollback recovery worker exited early at $phase (exit $($recovery.ExitCode))" }
                Start-Sleep -Milliseconds 50
            }
            if (!(Test-Path -LiteralPath $ready)) { throw "Rollback recovery worker did not signal readiness at $phase" }
            Stop-Process -Id $waiter.Id -Force
            $recovery.WaitForExit()
            if ($recovery.ExitCode -ne 0) { throw "Rollback recovery failed at $phase (exit $($recovery.ExitCode))" }
        }
        finally {
            if ($waiter -and !$waiter.HasExited) { Stop-Process -Id $waiter.Id -Force -ErrorAction SilentlyContinue }
            if ($recovery -and !$recovery.HasExited) { Stop-Process -Id $recovery.Id -Force -ErrorAction SilentlyContinue }
        }

        $status = Get-Content -LiteralPath $result -Raw | ConvertFrom-Json
        if ($status.status -ne "success" -or $status.action -ne "rollback" -or $status.phase -ne "rollback_committed") {
            throw "Unexpected rollback recovery result at ${phase}: $($status | ConvertTo-Json -Compress)"
        }
        if ((Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $oldParent -Algorithm SHA256).Hash) {
            throw "CLI image mismatch after rollback recovery at $phase"
        }
        if ((Get-FileHash -LiteralPath $helper -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $helperOld -Algorithm SHA256).Hash) {
            throw "Helper image mismatch after rollback recovery at $phase"
        }
        # Rollback consumes both previous-version backups and removes the
        # snapshots of the failed pair only after the restored pair is verified.
        $rollbackArtifacts = @(
            $journal,
            $state.paths.cli_stage,
            $state.paths.helper_stage,
            $state.paths.helper_worker_stage,
            $state.paths.helper_self_copy,
            $state.paths.cli_backup,
            $state.paths.helper_backup,
            $state.paths.cli_failed,
            $state.paths.helper_failed
        )
        foreach ($artifact in $rollbackArtifacts) {
            if (Test-Path -LiteralPath ([string]$artifact)) {
                if ([string]$artifact -eq [string]$state.paths.cli_failed) {
                    $expected = ([string]$state.sha256.cli_previous).ToLowerInvariant()
                    $actual = (Get-FileHash -LiteralPath ([string]$artifact) -Algorithm SHA256).Hash.ToLowerInvariant()
                    if ($actual -eq $expected -and !(Test-Path -LiteralPath $journal)) {
                        Write-Host "PASS: verified failed CLI snapshot retained after rollback"
                        continue
                    }
                }
                if ([string]$artifact -eq [string]$state.paths.helper_failed) {
                    $expected = ([string]$state.sha256.helper_previous).ToLowerInvariant()
                    $actual = (Get-FileHash -LiteralPath ([string]$artifact) -Algorithm SHA256).Hash.ToLowerInvariant()
                    if ($actual -eq $expected -and !(Test-Path -LiteralPath $journal)) {
                        Write-Host "PASS: verified failed helper snapshot retained after rollback"
                        continue
                    }
                }
                if ([string]$artifact -eq [string]$state.paths.helper_self_copy) {
                    $expected = ([string]$state.sha256.helper_worker).ToLowerInvariant()
                    $actual = (Get-FileHash -LiteralPath ([string]$artifact) -Algorithm SHA256).Hash.ToLowerInvariant()
                    if ($actual -eq $expected -and !(Test-Path -LiteralPath $journal)) {
                        Write-Host "PASS: verified rollback helper self-copy cleanup completed via Windows deferred-delete fallback"
                        continue
                    }
                }
                throw "Rollback recovery left an uncleaned disposable artifact after phase $phase - $artifact"
            }
        }
        Write-Host "PASS: crash during rollback at $phase recovered the previous CLI/helper pair and completed cleanup"
    }
    # A first paired install can start from a legacy CLI-only directory.
    # Rollback must restore the CLI and remove the newly introduced helper.
    # Include a crash after the durable removal intent and another immediately
    # after deletion, before the journal advances to helper_restored.
    $legacyRollbackPhases = @(
        "failed_pair_durable",
        "failed_pair_durable:remove_helper",
        "failed_pair_durable:remove_helper:removed",
        "helper_restored",
        "helper_restored:restore_cli",
        "cli_restored",
        "rollback_committed"
    )
    foreach ($phase in $legacyRollbackPhases) {
        $expectedPhase = $phase.Split(":")[0]
        $expectedPending = ""
        if ($phase -like "failed_pair_durable:remove_helper*") { $expectedPending = "remove_helper" }
        elseif ($phase.Contains(":")) { $expectedPending = $phase.Substring($phase.IndexOf(":") + 1) }
        $caseName = $phase.Replace(":", "-")
        $caseRoot = Join-Path $root ("legacy-rollback-" + $caseName)
        New-Item -ItemType Directory -Path $caseRoot | Out-Null
        $target = Join-Path $caseRoot "routeweaver.exe"
        $helper = Join-Path $caseRoot "routeweaver-update-helper.exe"
        $stage = Join-Path $caseRoot "stage.exe"
        $journal = "$target.update-transaction.json"
        $result = "$target.update-result.json"
        $ready = "$target.update-ready"
        $cliBackup = "$target.previous"
        $helperBackup = "$helper.previous"
        Copy-Item -LiteralPath $oldParent -Destination $target
        Copy-Item -LiteralPath $newParent -Destination $stage

        # Install the paired release into a directory that has never had a helper.
        $oldNewHelperEnv = $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER
        $oldCrashEnv = $env:ROUTEWEAVER_TEST_CRASH_PHASE
        $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER = $helperCrash
        Remove-Item Env:ROUTEWEAVER_TEST_CRASH_PHASE -ErrorAction SilentlyContinue
        try {
            $installParent = Start-Process -FilePath $target -ArgumentList ('--install "' + $stage + '"') -PassThru -Wait
            if ($installParent.ExitCode -ne 0) { throw "Legacy migration install failed for rollback phase $phase" }
        }
        finally {
            $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER = $oldNewHelperEnv
            if ($null -eq $oldCrashEnv) { Remove-Item Env:ROUTEWEAVER_TEST_CRASH_PHASE -ErrorAction SilentlyContinue }
            else { $env:ROUTEWEAVER_TEST_CRASH_PHASE = $oldCrashEnv }
        }
        if (!(Test-Path -LiteralPath $cliBackup)) { throw "Legacy migration did not retain the previous CLI for $phase" }
        if (Test-Path -LiteralPath $helperBackup) { throw "Legacy migration unexpectedly created a previous-helper backup for $phase" }
        if ((Get-FileHash -LiteralPath $helper -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $helperCrash -Algorithm SHA256).Hash) {
            throw "E2E helper was not installed from the legacy CLI-only state before rollback phase $phase"
        }

        # Inject process loss into the rollback helper at the selected boundary.
        $env:ROUTEWEAVER_TEST_CRASH_PHASE = $phase
        try {
            $rollbackParent = Start-Process -FilePath $target -ArgumentList '--rollback' -PassThru -Wait
        }
        finally {
            if ($null -eq $oldCrashEnv) { Remove-Item Env:ROUTEWEAVER_TEST_CRASH_PHASE -ErrorAction SilentlyContinue }
            else { $env:ROUTEWEAVER_TEST_CRASH_PHASE = $oldCrashEnv }
        }
        if ($rollbackParent.ExitCode -ne 0) { throw "Legacy rollback parent failed for crash phase $phase (exit $($rollbackParent.ExitCode))" }

        $deadline = (Get-Date).AddSeconds(15)
        while (!(Test-Path -LiteralPath $journal) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 50 }
        if (!(Test-Path -LiteralPath $journal)) { throw "No legacy rollback journal remained after injected crash at $phase" }
        $state = Get-Content -LiteralPath $journal -Raw | ConvertFrom-Json
        if ($state.action -ne "rollback" -or $state.phase -ne $expectedPhase -or [string]$state.pending_operation -ne $expectedPending) {
            throw "Expected legacy rollback crash at $phase, journal action/phase/pending is $($state.action)/$($state.phase):$($state.pending_operation)"
        }
        $worker = [string]$state.paths.helper_self_copy
        if (!(Test-Path -LiteralPath $worker)) { throw "Legacy rollback recovery worker missing after crash at $phase" }

        $waiter = Start-Process -FilePath $env:ComSpec -ArgumentList '/c','ping -n 60 127.0.0.1 > nul' -PassThru
        $args = @("transaction-v2", "rollback", [string]$waiter.Id, $journal, $result, $ready)
        $quoted = ($args | ForEach-Object { '"' + $_.Replace('"','""') + '"' }) -join " "
        $recovery = $null
        try {
            $recovery = Start-Process -FilePath $worker -ArgumentList $quoted -PassThru
            $readyDeadline = (Get-Date).AddSeconds(10)
            while (!(Test-Path -LiteralPath $ready) -and (Get-Date) -lt $readyDeadline) {
                if ($recovery.HasExited) { throw "Legacy rollback recovery exited early at $phase (exit $($recovery.ExitCode))" }
                Start-Sleep -Milliseconds 50
            }
            if (!(Test-Path -LiteralPath $ready)) { throw "Legacy rollback recovery did not signal readiness at $phase" }
            Stop-Process -Id $waiter.Id -Force
            $recovery.WaitForExit()
            if ($recovery.ExitCode -ne 0) { throw "Legacy rollback recovery failed at $phase (exit $($recovery.ExitCode))" }
        }
        finally {
            if ($waiter -and !$waiter.HasExited) { Stop-Process -Id $waiter.Id -Force -ErrorAction SilentlyContinue }
            if ($recovery -and !$recovery.HasExited) { Stop-Process -Id $recovery.Id -Force -ErrorAction SilentlyContinue }
        }

        $status = Get-Content -LiteralPath $result -Raw | ConvertFrom-Json
        if ($status.status -ne "success" -or $status.action -ne "rollback" -or $status.phase -ne "rollback_committed") {
            throw "Unexpected legacy rollback recovery result at $($phase): $($status | ConvertTo-Json -Compress)"
        }
        if ((Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $oldParent -Algorithm SHA256).Hash) {
            throw "CLI image mismatch after legacy rollback recovery at $phase"
        }
        if (Test-Path -LiteralPath $helper) { throw "Helper target remained after legacy rollback recovery at $phase" }
        if (Test-Path -LiteralPath $helperBackup) { throw "Unexpected previous-helper backup remained after legacy rollback recovery at $phase" }

        $legacyArtifacts = @(
            $journal,
            $state.paths.cli_stage,
            $state.paths.helper_stage,
            $state.paths.helper_worker_stage,
            $state.paths.helper_self_copy,
            $state.paths.cli_backup,
            $state.paths.helper_backup,
            $state.paths.cli_failed,
            $state.paths.helper_failed
        )
        foreach ($artifact in $legacyArtifacts) {
            if (Test-Path -LiteralPath ([string]$artifact)) {
                if ([string]$artifact -eq [string]$state.paths.cli_failed) {
                    $expected = ([string]$state.sha256.cli_previous).ToLowerInvariant()
                    $actual = (Get-FileHash -LiteralPath ([string]$artifact) -Algorithm SHA256).Hash.ToLowerInvariant()
                    if ($actual -eq $expected -and !(Test-Path -LiteralPath $journal)) {
                        Write-Host "PASS: verified failed CLI snapshot retained after legacy rollback"
                        continue
                    }
                }
                if ([string]$artifact -eq [string]$state.paths.helper_failed) {
                    $expected = ([string]$state.sha256.helper_previous).ToLowerInvariant()
                    $actual = (Get-FileHash -LiteralPath ([string]$artifact) -Algorithm SHA256).Hash.ToLowerInvariant()
                    if ($actual -eq $expected -and !(Test-Path -LiteralPath $journal)) {
                        Write-Host "PASS: verified failed helper snapshot retained after legacy rollback"
                        continue
                    }
                }
                if ([string]$artifact -eq [string]$state.paths.helper_self_copy) {
                    $expected = ([string]$state.sha256.helper_worker).ToLowerInvariant()
                    $actual = (Get-FileHash -LiteralPath ([string]$artifact) -Algorithm SHA256).Hash.ToLowerInvariant()
                    if ($actual -eq $expected -and !(Test-Path -LiteralPath $journal)) {
                        Write-Host "PASS: verified legacy rollback helper self-copy cleanup completed via Windows deferred-delete fallback"
                        continue
                    }
                }
                throw "Legacy rollback left an uncleaned artifact after phase $phase - $artifact"
            }
        }
        Write-Host "PASS: crash during legacy rollback at $phase recovered the original CLI-only state and completed cleanup"
    }
}
finally {
    Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
}
