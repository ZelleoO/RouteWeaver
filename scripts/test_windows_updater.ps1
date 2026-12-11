$ErrorActionPreference = "Stop"
$root = Join-Path $env:TEMP ("routeweaver-updater-e2e-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $root | Out-Null
$helperOld = Join-Path $root "routeweaver-helper-old.exe"
$helperNew = Join-Path $root "routeweaver-helper-new.exe"
$helperCrash = Join-Path $root "routeweaver-helper-crash-e2e.exe"
& go build -trimpath -o $helperOld ./cmd/routeweaver-update-helper/testdata/legacy-helper
if ($LASTEXITCODE -ne 0) { throw "Could not build legacy protocol-v1 update helper" }
& go build -trimpath -ldflags "-X main.helperBuildID=new" -o $helperNew ./cmd/routeweaver-update-helper
if ($LASTEXITCODE -ne 0) { throw "Could not build new update helper" }
& go build -trimpath -tags updater_e2e -ldflags "-X main.helperBuildID=crash-e2e" -o $helperCrash ./cmd/routeweaver-update-helper
if ($LASTEXITCODE -ne 0) { throw "Could not build isolated crash-injection E2E helper" }
$oldParent = Join-Path $root "old-parent.exe"
$newParent = Join-Path $root "new-parent.exe"
$target = Join-Path $root "routeweaver.exe"
$helper = Join-Path $root "routeweaver-update-helper.exe"
$backup = "$target.previous"
$result = "$target.update-result.json"
$ready = "$target.update-ready"

try {
    & go build -trimpath -ldflags "-X main.version=old" -o $oldParent ./cmd/routeweaver-updater-e2e-parent
    if ($LASTEXITCODE -ne 0) { throw "Could not build old Windows parent executable" }
    & go build -trimpath -ldflags "-X main.version=new" -o $newParent ./cmd/routeweaver-updater-e2e-parent
    if ($LASTEXITCODE -ne 0) { throw "Could not build new Windows parent executable" }

    # Crash only after backups_durable is atomically persisted and re-opened.
    # The explicitly tagged worker then leaves a durable self-copy for recovery.
    $crashRoot = Join-Path $root "crash-recovery"
    New-Item -ItemType Directory -Path $crashRoot | Out-Null
    $crashTarget = Join-Path $crashRoot "routeweaver.exe"
    $crashHelperTarget = Join-Path $crashRoot "routeweaver-update-helper.exe"
    $crashStage = Join-Path $crashRoot "routeweaver-stage.exe"
    Copy-Item -LiteralPath $oldParent -Destination $crashTarget
    Copy-Item -LiteralPath $helperOld -Destination $crashHelperTarget
    Copy-Item -LiteralPath $newParent -Destination $crashStage
    $previousHelperEnv = $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER
    $previousCrashEnv = $env:ROUTEWEAVER_TEST_CRASH_PHASE
    $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER = $helperCrash
    $env:ROUTEWEAVER_TEST_CRASH_PHASE = "backups_durable"
    try {
        $crashParent = Start-Process -FilePath $crashTarget -ArgumentList ('--install "' + $crashStage + '"') -PassThru -Wait
    }
    finally {
        $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER = $previousHelperEnv
        $env:ROUTEWEAVER_TEST_CRASH_PHASE = $previousCrashEnv
    }
    if ($crashParent.ExitCode -ne 0) { throw "Crash-injection parent failed with exit code $($crashParent.ExitCode)" }
    $crashJournalPath = "$crashTarget.update-transaction.json"
    $crashDeadline = (Get-Date).AddSeconds(15)
    while (!(Test-Path -LiteralPath $crashJournalPath) -and (Get-Date) -lt $crashDeadline) { Start-Sleep -Milliseconds 50 }
    if (!(Test-Path -LiteralPath $crashJournalPath)) { throw "Crash-injection helper did not leave its transaction journal" }
    $crashJournal = Get-Content -LiteralPath $crashJournalPath -Raw | ConvertFrom-Json
    if ($crashJournal.phase -ne "backups_durable") { throw "Crash injection did not stop at backups_durable (phase $($crashJournal.phase))" }
    $recoveryWorker = $crashJournal.paths.helper_self_copy
    if (!(Test-Path -LiteralPath $recoveryWorker)) { throw "Crash injection did not preserve the helper recovery self-copy" }
    $crashResult = "$crashTarget.update-result.json"
    $crashReady = "$crashTarget.update-ready"
    # Recovery still needs a live parent handle; use a disposable waiter process
    # because the original updater parent has already exited after the crash.
    $recoveryWaiter = Start-Process -FilePath $env:ComSpec -ArgumentList '/c','ping -n 60 127.0.0.1 > nul' -PassThru
    try {
        $recoveryArgs = @("transaction-v2", "install", [string]$recoveryWaiter.Id, $crashJournalPath, $crashResult, $crashReady)
        $recoveryQuoted = ($recoveryArgs | ForEach-Object { '"' + $_.Replace('"','""') + '"' }) -join " "
        $recovery = Start-Process -FilePath $recoveryWorker -ArgumentList $recoveryQuoted -PassThru
        $recoveryReadyDeadline = (Get-Date).AddSeconds(10)
        while (!(Test-Path -LiteralPath $crashReady) -and (Get-Date) -lt $recoveryReadyDeadline) {
            if ($recovery.HasExited) { throw "Recovery helper exited before readiness (exit $($recovery.ExitCode))" }
            Start-Sleep -Milliseconds 50
        }
        if (!(Test-Path -LiteralPath $crashReady)) { throw "Recovery helper did not signal readiness" }
        # Several independent processes race for the same transaction lock.
        # None may enter while the recovery worker owns it.
        $competitors = @()
        for ($i = 0; $i -lt 6; $i++) {
            $competitors += Start-Process -FilePath $recoveryWorker -ArgumentList $recoveryQuoted -PassThru
        }
        foreach ($competitor in $competitors) {
            $competitor.WaitForExit()
            if ($competitor.ExitCode -eq 0) {
                throw "Concurrent helper $($competitor.Id) unexpectedly entered an active transaction"
            }
        }
        if ($recoveryWaiter -and !$recoveryWaiter.HasExited) { Stop-Process -Id $recoveryWaiter.Id -Force }
        $recovery.WaitForExit()
        if ($recovery.ExitCode -ne 0) { throw "Recovery helper failed after injected crash (exit $($recovery.ExitCode))" }
    }
    finally {
        foreach ($competitor in $competitors) {
            if ($competitor -and !$competitor.HasExited) { Stop-Process -Id $competitor.Id -Force -ErrorAction SilentlyContinue }
        }
        if ($recoveryWaiter -and !$recoveryWaiter.HasExited) { Stop-Process -Id $recoveryWaiter.Id -Force -ErrorAction SilentlyContinue }
        if ($recovery -and !$recovery.HasExited) { Stop-Process -Id $recovery.Id -Force -ErrorAction SilentlyContinue }
    }
    $recoveryStatus = Get-Content -LiteralPath $crashResult -Raw | ConvertFrom-Json
    if ($recoveryStatus.status -ne "success" -or $recoveryStatus.phase -ne "committed") { throw "Recovery did not commit the interrupted transaction: $($recoveryStatus | ConvertTo-Json -Compress)" }
    if ((Get-FileHash -LiteralPath $crashTarget -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $newParent -Algorithm SHA256).Hash) { throw "Crash recovery did not install the expected CLI image" }
    if ((Get-FileHash -LiteralPath $crashHelperTarget -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $helperCrash -Algorithm SHA256).Hash) { throw "Crash recovery did not install the expected helper image" }
    Write-Host "PASS: helper process crash after durable backups was recovered by a fresh helper process"

    Copy-Item -LiteralPath $oldParent -Destination $target
    Copy-Item -LiteralPath $helperOld -Destination $helper

    function Wait-TransactionLockRelease([string]$target) {
        $lockPath = "$target.update-lock"
        if (!(Test-Path -LiteralPath $lockPath)) { return }
        $deadline = (Get-Date).AddSeconds(10)
        while ((Get-Date) -lt $deadline) {
            $stream = $null
            try {
                $stream = [System.IO.File]::Open($lockPath, [System.IO.FileMode]::Open, [System.IO.FileAccess]::ReadWrite, [System.IO.FileShare]::ReadWrite)
                $stream.Lock(0, 1)
                $stream.Unlock(0, 1)
                return
            }
            catch [System.IO.IOException] {
                Start-Sleep -Milliseconds 50
            }
            finally {
                if ($stream) { $stream.Dispose() }
            }
        }
        throw "Windows updater helper did not release its installation lock"
    }

    function Invoke-ParentUpdater([string]$action, [string]$staged) {
        if (Test-Path -LiteralPath $result) { Remove-Item -LiteralPath $result -Force }
        if (Test-Path -LiteralPath $ready) { Remove-Item -LiteralPath $ready -Force }
        if ($action -eq "install") {
            $arguments = @("--install", $staged)
        } elseif ($action -eq "rollback") {
            $arguments = @("--rollback")
        } else {
            throw "Unsupported E2E action: $action"
        }
        $quoted = ($arguments | ForEach-Object { '"' + $_.Replace('"','""') + '"' }) -join " "
        # The target itself is the running parent executable. The production
        # updater starts its helper and waits until it has opened a process handle.
        $previousWorker = $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER
        $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER = $helperNew
        try { $parent = Start-Process -FilePath $target -ArgumentList $quoted -PassThru -Wait }
        finally { $env:ROUTEWEAVER_UPDATER_E2E_NEW_HELPER = $previousWorker }
        if ($parent.ExitCode -ne 0) { throw "RouteWeaver updater parent failed with exit code $($parent.ExitCode)" }
        $deadline = (Get-Date).AddSeconds(30)
        while (!(Test-Path -LiteralPath $result) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 100 }
        if (!(Test-Path -LiteralPath $result)) { throw "Windows helper did not write its result file" }
        $status = Get-Content -LiteralPath $result -Raw | ConvertFrom-Json
        if ($status.status -ne "success" -or $status.action -ne $action) { throw "Helper reported failure: $($status | ConvertTo-Json -Compress)" }
        if (Test-Path -LiteralPath $ready) { throw "Helper did not remove its readiness marker" }
        Wait-TransactionLockRelease $target
    }

        # Switch from the intentionally legacy starting helper to the protocol-v2 helper for the digest-validation test.
    Copy-Item -LiteralPath $helperNew -Destination $helper -Force
# Negative process-level test: a staged binary with a wrong digest must
    # never replace the target or create/consume the rollback backup.
    $badStage = Join-Path $root "bad-digest-stage.exe"
    Copy-Item -LiteralPath $newParent -Destination $badStage
    $waiter = Start-Process -FilePath $env:ComSpec -ArgumentList '/c','ping -n 6 127.0.0.1 > nul' -PassThru
    $badArgs = @("install", [string]$waiter.Id, $target, $badStage, $backup, $result, $ready, ("0" * 64))
    $badQuoted = ($badArgs | ForEach-Object { '"' + $_.Replace('"','""') + '"' }) -join " "
    $badHelper = $null
    try {
        $stdout = Join-Path $root "bad-helper.stdout.log"
    $stderr = Join-Path $root "bad-helper.stderr.log"
        Write-Host ("HELPER_PATH=" + $helper)
    Write-Host ("HELPER_SHA256=" + (Get-FileHash -LiteralPath $helper -Algorithm SHA256).Hash)
    & $helper version
    Write-Host ("HELPER_VERSION_EXIT=" + $LASTEXITCODE)
    & $helper protocol-version
    Write-Host ("HELPER_PROTOCOL_EXIT=" + $LASTEXITCODE)
$badHelper = Start-Process -FilePath $helper -ArgumentList $badQuoted -PassThru -RedirectStandardOutput $stdout -RedirectStandardError $stderr
        $readyDeadline = (Get-Date).AddSeconds(10)
        while (!(Test-Path -LiteralPath $ready) -and (Get-Date) -lt $readyDeadline) {
            if ($badHelper.HasExited) { if (Test-Path $stdout) { Get-Content $stdout }; if (Test-Path $stderr) { Get-Content $stderr }; throw "Windows helper exited before signaling readiness (exit $($badHelper.ExitCode))" }
            Start-Sleep -Milliseconds 50
        }
        if (!(Test-Path -LiteralPath $ready)) { throw "Windows helper did not signal readiness for invalid-digest test" }
        $waiter.WaitForExit()
        $badHelper.WaitForExit()
        if ($badHelper.ExitCode -eq 0) { throw "Windows helper accepted a staged binary with an invalid SHA-256" }
        if (!(Test-Path -LiteralPath $result)) { throw "Windows helper did not report invalid-digest failure" }
        $badStatus = Get-Content -LiteralPath $result -Raw | ConvertFrom-Json
        if ($badStatus.status -ne "error" -or $badStatus.action -ne "install" -or $badStatus.error -notmatch "SHA-256") {
            throw "Unexpected invalid-digest helper result: $($badStatus | ConvertTo-Json -Compress)"
        }
        if ((Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $oldParent -Algorithm SHA256).Hash) {
            throw "Invalid-digest update modified the current executable"
        }
        if (Test-Path -LiteralPath $backup) { throw "Invalid-digest update created a rollback backup before validation" }
        if (Test-Path -LiteralPath $ready) { throw "Invalid-digest helper did not remove its readiness marker" }
        Write-Host "PASS: helper process rejected a staged binary with a mismatched SHA-256 without changing target or backup"
    }
    finally {
        if ($badHelper -and !$badHelper.HasExited) { Stop-Process -Id $badHelper.Id -Force -ErrorAction SilentlyContinue }
        if ($waiter -and !$waiter.HasExited) { Stop-Process -Id $waiter.Id -Force -ErrorAction SilentlyContinue }
    }
    if (Test-Path -LiteralPath $result) { Remove-Item -LiteralPath $result -Force }

    # Restore the legacy helper after the protocol-v2 negative test so production install verifies the real previous image.
    Copy-Item -LiteralPath $helperOld -Destination $helper -Force
    $stage = Join-Path $root "install-stage.exe"
    Copy-Item -LiteralPath $newParent -Destination $stage
    Invoke-ParentUpdater "install" $stage
    if ((& $target --version) -ne "new") { throw "Windows self-update did not install the new executable image" }
    if ((Get-FileHash -LiteralPath $backup -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $oldParent -Algorithm SHA256).Hash) {
        throw "Windows self-update did not preserve the previous executable image"
    }
    if ((& $helper version) -ne "RouteWeaver update helper new") { throw "Windows self-update did not install the new helper image" }
    if ((& $helper protocol-version) -ne "2") { throw "Windows self-update did not install a protocol-v2 helper" }
    if ((Get-FileHash -LiteralPath "$helper.previous" -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $helperOld -Algorithm SHA256).Hash) {
        Write-Host ("HELPER_OLD=" + (Get-FileHash -LiteralPath $helperOld -Algorithm SHA256).Hash)
    Write-Host ("HELPER_TARGET=" + (Get-FileHash -LiteralPath $helper -Algorithm SHA256).Hash)
    if (Test-Path -LiteralPath "$helper.previous") { Write-Host ("HELPER_BACKUP=" + (Get-FileHash -LiteralPath "$helper.previous" -Algorithm SHA256).Hash) } else { Write-Host "HELPER_BACKUP=MISSING" }
    if (Test-Path -LiteralPath "$target.update-transaction.json") { Get-Content -LiteralPath "$target.update-transaction.json" -Raw | Write-Host }
throw "Windows self-update did not preserve the previous helper image"
    }
    Write-Host "PASS: production installer lifecycle replaced a running/locked executable and retained backup (deterministic provenance verifier)"

    # A failed rollback must preserve both the current image and the known-good backup.
    if (Test-Path -LiteralPath $result) { Remove-Item -LiteralPath $result -Force }
    $badRollbackStage = Join-Path $root "bad-rollback-stage.exe"
    Copy-Item -LiteralPath $oldParent -Destination $badRollbackStage
    $rollbackWaiter = Start-Process -FilePath $env:ComSpec -ArgumentList '/c','ping -n 6 127.0.0.1 > nul' -PassThru
    $badRollbackArgs = @("rollback", [string]$rollbackWaiter.Id, $target, $badRollbackStage, $backup, $result, $ready, ("0" * 64))
    $badRollbackQuoted = ($badRollbackArgs | ForEach-Object { '"' + $_.Replace('"','""') + '"' }) -join " "
    $badRollbackHelper = $null
    try {
        $badRollbackHelper = Start-Process -FilePath $helper -ArgumentList $badRollbackQuoted -PassThru
        $readyDeadline = (Get-Date).AddSeconds(10)
        while (!(Test-Path -LiteralPath $ready) -and (Get-Date) -lt $readyDeadline) {
            if ($badRollbackHelper.HasExited) { throw "Windows rollback helper exited before signaling readiness (exit $($badRollbackHelper.ExitCode))" }
            Start-Sleep -Milliseconds 50
        }
        if (!(Test-Path -LiteralPath $ready)) { throw "Windows rollback helper did not signal readiness for invalid-digest test" }
        $rollbackWaiter.WaitForExit()
        $badRollbackHelper.WaitForExit()
        if ($badRollbackHelper.ExitCode -eq 0) { throw "Windows helper accepted an invalid rollback staged-binary SHA-256" }
        if (!(Test-Path -LiteralPath $result)) { throw "Windows rollback helper did not report invalid-digest failure" }
        $badRollbackStatus = Get-Content -LiteralPath $result -Raw | ConvertFrom-Json
        if ($badRollbackStatus.status -ne "error" -or $badRollbackStatus.action -ne "rollback" -or $badRollbackStatus.error -notmatch "SHA-256") {
            throw "Unexpected invalid-digest rollback result: $($badRollbackStatus | ConvertTo-Json -Compress)"
        }
        if ((Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $newParent -Algorithm SHA256).Hash) {
            throw "Invalid-digest rollback modified the current executable"
        }
        if ((Get-FileHash -LiteralPath $backup -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $oldParent -Algorithm SHA256).Hash) {
            throw "Invalid-digest rollback modified or consumed the known-good backup"
        }
        if (Test-Path -LiteralPath "$target.failed") { throw "Invalid-digest rollback created a failed-image copy before validation" }
        if (Test-Path -LiteralPath $ready) { throw "Invalid-digest rollback helper did not remove its readiness marker" }
        Write-Host "PASS: helper process rejected invalid rollback payload without changing current executable or known-good backup"
    }
    finally {
        if ($badRollbackHelper -and !$badRollbackHelper.HasExited) { Stop-Process -Id $badRollbackHelper.Id -Force -ErrorAction SilentlyContinue }
        if ($rollbackWaiter -and !$rollbackWaiter.HasExited) { Stop-Process -Id $rollbackWaiter.Id -Force -ErrorAction SilentlyContinue }
    }
    if (Test-Path -LiteralPath $result) { Remove-Item -LiteralPath $result -Force }

    Invoke-ParentUpdater "rollback" ""
    if ((& $target --version) -ne "old") { throw "Windows self-update rollback did not restore the previous executable image" }
    $failedImages = @(Get-ChildItem -LiteralPath $root -Filter "routeweaver-failed-*.exe")
    Write-Host ("FAILED_IMAGE_COUNT=" + $failedImages.Count)
    Write-Host ("FAILED_IMAGES=" + (($failedImages | ForEach-Object { $_.Name }) -join ";"))
    Write-Host ("FAILED_RESULT=" + (Get-Content -LiteralPath "$target.update-result.json" -Raw))

    Get-ChildItem -LiteralPath $root -Force | Select-Object Name,Length,LastWriteTime | Format-Table -AutoSize | Out-String | Write-Host
    if (Test-Path -LiteralPath "$target.update-transaction.json") { Get-Content -LiteralPath "$target.update-transaction.json" -Raw | Write-Host }
    if ($failedImages.Count -ne 1) { throw "Rollback did not preserve exactly one failed CLI image" }
    $failedCopy = Join-Path $root "failed.exe"
    Copy-Item -LiteralPath $failedImages[0].FullName -Destination $failedCopy
    if ((& $failedCopy --version) -ne "new") { throw "Rollback did not preserve the replaced executable image" }
    if ((& $helper version) -ne "RouteWeaver update helper legacy") { throw "Paired rollback did not restore the old helper" }
    $failedHelpers = @(Get-ChildItem -LiteralPath $root -Filter "routeweaver-update-helper-failed-*.exe")
    if ($failedHelpers.Count -ne 1 -or (& $failedHelpers[0].FullName version) -ne "RouteWeaver update helper new") { throw "Paired rollback did not preserve the replaced helper image" }
    Remove-Item -LiteralPath $failedImages[0].FullName -Force
    Remove-Item -LiteralPath $failedHelpers[0].FullName -Force
    if (Test-Path -LiteralPath $backup) { throw "Rollback did not consume previous-version backup" }
    if (Test-Path -LiteralPath "$helper.previous") { throw "Rollback did not consume previous-helper backup" }

    # Exercise the actual RouteWeaver CLI rollback command in a separate process,
    # not only the updater package through the test-only parent executable.
    $cliRoot = Join-Path $root "cli-test"
    New-Item -ItemType Directory -Path $cliRoot | Out-Null
    $cliOld = Join-Path $root "routeweaver-cli-old.exe"
    $cliNew = Join-Path $root "routeweaver-cli-new.exe"
    $cliTarget = Join-Path $cliRoot "routeweaver.exe"
    $cliBackup = "$cliTarget.previous"
    $cliResult = "$cliTarget.update-result.json"
    & go build -trimpath -ldflags "-X main.version=cli-old" -o $cliOld ./cmd/routeweaver
    if ($LASTEXITCODE -ne 0) { throw "Could not build old RouteWeaver CLI executable" }
    & go build -trimpath -ldflags "-X main.version=cli-new" -o $cliNew ./cmd/routeweaver
    if ($LASTEXITCODE -ne 0) { throw "Could not build new RouteWeaver CLI executable" }
    Copy-Item -LiteralPath $cliNew -Destination $cliTarget
    $cliHelperTarget = Join-Path $cliRoot "routeweaver-update-helper.exe"
    Copy-Item -LiteralPath $helperNew -Destination $cliHelperTarget
    Copy-Item -LiteralPath $helperOld -Destination "$cliHelperTarget.previous"
    Copy-Item -LiteralPath $cliOld -Destination $cliBackup

    # Bind both previous backups and the installed pair before invoking the CLI.
    $rollbackManifest = [ordered]@{
        schema_version = 1
        transaction_id = [guid]::NewGuid().ToString("N")
        previous_cli_sha256 = (Get-FileHash -LiteralPath $cliBackup -Algorithm SHA256).Hash.ToLowerInvariant()
        previous_helper_sha256 = (Get-FileHash -LiteralPath "$cliHelperTarget.previous" -Algorithm SHA256).Hash.ToLowerInvariant()
        installed_cli_sha256 = (Get-FileHash -LiteralPath $cliTarget -Algorithm SHA256).Hash.ToLowerInvariant()
        installed_helper_sha256 = (Get-FileHash -LiteralPath $cliHelperTarget -Algorithm SHA256).Hash.ToLowerInvariant()
    }
    $manifestJson = $rollbackManifest | ConvertTo-Json -Compress
    [System.IO.File]::WriteAllText("$cliBackup.manifest.json", $manifestJson, [System.Text.UTF8Encoding]::new($false))

    $cliProcess = Start-Process -FilePath $cliTarget -ArgumentList "rollback-self-update" -PassThru -Wait
    if ($cliProcess.ExitCode -ne 0) { throw "Actual RouteWeaver CLI rollback command failed with exit code $($cliProcess.ExitCode)" }
    $cliDeadline = (Get-Date).AddSeconds(30)
    while (!(Test-Path -LiteralPath $cliResult) -and (Get-Date) -lt $cliDeadline) { Start-Sleep -Milliseconds 100 }
    if (!(Test-Path -LiteralPath $cliResult)) { throw "Actual RouteWeaver CLI rollback did not produce a helper result" }
    $cliStatus = Get-Content -LiteralPath $cliResult -Raw | ConvertFrom-Json
    if ($cliStatus.status -ne "success" -or $cliStatus.action -ne "rollback") {
        throw "Actual RouteWeaver CLI rollback helper reported failure: $($cliStatus | ConvertTo-Json -Compress)"
    }
    if ((& $cliTarget version) -ne "RouteWeaver cli-old") { throw "Actual RouteWeaver CLI rollback did not restore the previous CLI executable" }
    $cliFailedMatches = @(Get-ChildItem -LiteralPath $cliRoot -Filter "routeweaver-failed-*.exe")
    if ($cliFailedMatches.Count -lt 1) { throw "Actual CLI rollback did not preserve its failed image" }
    $cliFailed = Join-Path $root "routeweaver-cli-failed.exe"
    Copy-Item -LiteralPath $cliFailedMatches[-1].FullName -Destination $cliFailed
    if ((& $cliFailed version) -ne "RouteWeaver cli-new") { throw "Actual RouteWeaver CLI rollback did not preserve the replaced CLI executable" }
    if (Test-Path -LiteralPath $cliBackup) { throw "Actual RouteWeaver CLI rollback did not consume the previous-version backup" }
    if (Test-Path -LiteralPath "$cliHelperTarget.previous") { throw "Actual RouteWeaver CLI rollback did not consume the previous-helper backup" }
    if (Test-Path -LiteralPath "$cliBackup.manifest.json") { throw "Actual RouteWeaver CLI rollback did not consume the rollback manifest" }
    Write-Host "PASS: actual RouteWeaver CLI rollback-self-update command restored the previous executable through the helper process"
    Write-Host "PASS: production updater.Rollback restored old executable and preserved failed version"
}
finally {
    Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
}
