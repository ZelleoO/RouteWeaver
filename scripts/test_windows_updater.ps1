$ErrorActionPreference = "Stop"
$root = Join-Path $env:TEMP ("routeweaver-updater-e2e-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $root | Out-Null
$helperSource = Join-Path (Get-Location) "routeweaver-update-helper.exe"
if (!(Test-Path -LiteralPath $helperSource -PathType Leaf)) { throw "Windows update helper is missing" }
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
    Copy-Item -LiteralPath $oldParent -Destination $target
    Copy-Item -LiteralPath $helperSource -Destination $helper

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
        $parent = Start-Process -FilePath $target -ArgumentList $quoted -PassThru -Wait
        if ($parent.ExitCode -ne 0) { throw "RouteWeaver updater parent failed with exit code $($parent.ExitCode)" }
        $deadline = (Get-Date).AddSeconds(30)
        while (!(Test-Path -LiteralPath $result) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 100 }
        if (!(Test-Path -LiteralPath $result)) { throw "Windows helper did not write its result file" }
        $status = Get-Content -LiteralPath $result -Raw | ConvertFrom-Json
        if ($status.status -ne "success" -or $status.action -ne $action) { throw "Helper reported failure: $($status | ConvertTo-Json -Compress)" }
        if (Test-Path -LiteralPath $ready) { throw "Helper did not remove its readiness marker" }
    }

    # Negative process-level test: a staged binary with a wrong digest must
    # never replace the target or create/consume the rollback backup.
    $badStage = Join-Path $root "bad-digest-stage.exe"
    Copy-Item -LiteralPath $newParent -Destination $badStage
    $waiter = Start-Process -FilePath $env:ComSpec -ArgumentList '/c','ping -n 6 127.0.0.1 > nul' -PassThru
    $badArgs = @("install", [string]$waiter.Id, $target, $badStage, $backup, $result, $ready, ("0" * 64))
    $badQuoted = ($badArgs | ForEach-Object { '"' + $_.Replace('"','""') + '"' }) -join " "
    $badHelper = $null
    try {
        $badHelper = Start-Process -FilePath $helper -ArgumentList $badQuoted -PassThru
        $readyDeadline = (Get-Date).AddSeconds(10)
        while (!(Test-Path -LiteralPath $ready) -and (Get-Date) -lt $readyDeadline) {
            if ($badHelper.HasExited) { throw "Windows helper exited before signaling readiness (exit $($badHelper.ExitCode))" }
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

    $stage = Join-Path $root "install-stage.exe"
    Copy-Item -LiteralPath $newParent -Destination $stage
    Invoke-ParentUpdater "install" $stage
    if ((& $target --version) -ne "new") { throw "Windows self-update did not install the new executable image" }
    if ((Get-FileHash -LiteralPath $backup -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $oldParent -Algorithm SHA256).Hash) {
        throw "Windows self-update did not preserve the previous executable image"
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
    $failedCopy = Join-Path $root "failed.exe"
    Copy-Item -LiteralPath "$target.failed" -Destination $failedCopy
    if ((& $failedCopy --version) -ne "new") { throw "Rollback did not preserve the replaced executable image" }

    if (Test-Path -LiteralPath $backup) { throw "Rollback did not consume previous-version backup" }

    # Exercise the actual RouteWeaver CLI rollback command in a separate process,
    # not only the updater package through the test-only parent executable.
    $cliOld = Join-Path $root "routeweaver-cli-old.exe"
    $cliNew = Join-Path $root "routeweaver-cli-new.exe"
    $cliTarget = Join-Path $root "routeweaver-cli.exe"
    $cliBackup = "$cliTarget.previous"
    $cliResult = "$cliTarget.update-result.json"
    & go build -trimpath -ldflags "-X main.version=cli-old" -o $cliOld ./cmd/routeweaver
    if ($LASTEXITCODE -ne 0) { throw "Could not build old RouteWeaver CLI executable" }
    & go build -trimpath -ldflags "-X main.version=cli-new" -o $cliNew ./cmd/routeweaver
    if ($LASTEXITCODE -ne 0) { throw "Could not build new RouteWeaver CLI executable" }
    Copy-Item -LiteralPath $cliNew -Destination $cliTarget
    Copy-Item -LiteralPath $helperSource -Destination (Join-Path $root "routeweaver-update-helper.exe")
    Copy-Item -LiteralPath $cliOld -Destination $cliBackup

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
    $cliFailed = Join-Path $root "routeweaver-cli-failed.exe"
    Copy-Item -LiteralPath "$cliTarget.failed" -Destination $cliFailed
    if ((& $cliFailed version) -ne "RouteWeaver cli-new") { throw "Actual RouteWeaver CLI rollback did not preserve the replaced CLI executable" }
    if (Test-Path -LiteralPath $cliBackup) { throw "Actual RouteWeaver CLI rollback did not consume the previous-version backup" }
    Write-Host "PASS: actual RouteWeaver CLI rollback-self-update command restored the previous executable through the helper process"
    Write-Host "PASS: production updater.Rollback restored old executable and preserved failed version"
}
finally {
    Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
}
