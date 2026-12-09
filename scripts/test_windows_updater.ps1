$ErrorActionPreference = "Stop"
$helper = Join-Path (Get-Location) "routeweaver-update-helper.exe"
if (!(Test-Path -LiteralPath $helper -PathType Leaf)) { throw "Windows update helper is missing" }
$workerScript = Join-Path $PSScriptRoot "windows_updater_worker.ps1"
$root = Join-Path $env:TEMP ("routeweaver-updater-e2e-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $root | Out-Null
$target = Join-Path $root "routeweaver.exe"
$backup = "$target.previous"
$result = "$target.update-result.json"
$ready = "$target.update-ready"

function Invoke-HelperAfterParentExit([string]$action, [string]$staged) {
    if (Test-Path -LiteralPath $result) { Remove-Item -LiteralPath $result -Force }
    $pidFile = Join-Path $root ("helper-" + $action + ".pid")
    $workerArgs = @(
        "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", $workerScript,
        "-HelperPath", $helper, "-Action", $action, "-Target", $target,
        "-Staged", $staged, "-Backup", $backup, "-Result", $result, "-Digest", (Get-FileHash -LiteralPath $staged -Algorithm SHA256).Hash.ToLowerInvariant(),
        "-HelperPidFile", $pidFile, "-ReadyPath", $ready
    )
    $quoted = ($workerArgs | ForEach-Object { '"' + $_.Replace('"','""') + '"' }) -join " "
    $worker = Start-Process -FilePath (Join-Path $PSHOME "powershell.exe") -ArgumentList $quoted -PassThru -Wait
    if ($worker.ExitCode -ne 0) { throw "Helper launcher worker failed with exit code $($worker.ExitCode)" }
    $deadline = (Get-Date).AddSeconds(30)
    while (!(Test-Path -LiteralPath $pidFile) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 100 }
    if (!(Test-Path -LiteralPath $pidFile)) { throw "Helper PID was not reported" }
    $helperPid = [int][System.IO.File]::ReadAllText($pidFile)
    while ((Get-Process -Id $helperPid -ErrorAction SilentlyContinue) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 100 }
    if (Get-Process -Id $helperPid -ErrorAction SilentlyContinue) { throw "Helper process timed out" }
    if (!(Test-Path -LiteralPath $result)) { throw "Helper did not write its result file" }
    $status = Get-Content -LiteralPath $result -Raw | ConvertFrom-Json
    if ($status.status -ne "success" -or $status.action -ne $action) { throw "Helper reported failure: $($status | ConvertTo-Json -Compress)" }
}

try {
    [System.IO.File]::WriteAllText($target, "old-binary")
    $stage = Join-Path $root "install-stage.exe"
    [System.IO.File]::WriteAllText($stage, "new-binary")
    Invoke-HelperAfterParentExit "install" $stage
    if ([System.IO.File]::ReadAllText($target) -ne "new-binary") { throw "Install did not replace the executable" }
    if ([System.IO.File]::ReadAllText($backup) -ne "old-binary") { throw "Install did not preserve the previous executable" }
    Write-Host "PASS: Windows helper waited for parent exit, installed new binary and retained backup"

    $rollbackStage = Join-Path $root "rollback-stage.exe"
    Copy-Item -LiteralPath $backup -Destination $rollbackStage
    Invoke-HelperAfterParentExit "rollback" $rollbackStage
    if ([System.IO.File]::ReadAllText($target) -ne "old-binary") { throw "Rollback did not restore the previous executable" }
    if ([System.IO.File]::ReadAllText("$target.failed") -ne "new-binary") { throw "Rollback did not preserve failed version" }
    if (Test-Path -LiteralPath $backup) { throw "Rollback did not consume previous-version backup" }
    Write-Host "PASS: Windows helper restored previous binary and retained failed version"
}
finally {
    Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
}
