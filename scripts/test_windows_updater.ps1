$ErrorActionPreference = "Stop"
$helper = Join-Path (Get-Location) "routeweaver-update-helper.exe"
if (!(Test-Path -LiteralPath $helper -PathType Leaf)) { throw "Windows update helper is missing" }
$root = Join-Path $env:TEMP ("routeweaver-updater-e2e-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $root | Out-Null
$oldParent = Join-Path $root "old-parent.exe"
$newParent = Join-Path $root "new-parent.exe"
$target = Join-Path $root "routeweaver.exe"
$backup = "$target.previous"
$result = "$target.update-result.json"
$ready = "$target.update-ready"

try {
    & go build -trimpath -ldflags "-X main.version=old" -o $oldParent ./cmd/routeweaver-updater-e2e-parent
    if ($LASTEXITCODE -ne 0) { throw "Could not build old Windows parent executable" }
    & go build -trimpath -ldflags "-X main.version=new" -o $newParent ./cmd/routeweaver-updater-e2e-parent
    if ($LASTEXITCODE -ne 0) { throw "Could not build new Windows parent executable" }
    Copy-Item -LiteralPath $oldParent -Destination $target

    function Invoke-HelperAfterParentExit([string]$action, [string]$staged) {
        if (Test-Path -LiteralPath $result) { Remove-Item -LiteralPath $result -Force }
        if (Test-Path -LiteralPath $ready) { Remove-Item -LiteralPath $ready -Force }
        $pidFile = Join-Path $root ("helper-" + $action + ".pid")
        $digest = (Get-FileHash -LiteralPath $staged -Algorithm SHA256).Hash.ToLowerInvariant()
        $parentArgs = @($helper, $action, $target, $staged, $backup, $result, $ready, $digest, $pidFile)
        $quoted = ($parentArgs | ForEach-Object { '"' + $_.Replace('"','""') + '"' }) -join " "
        # The target itself is the running parent executable. Windows keeps its
        # image mapped until this process exits; the helper must wait before rename.
        $parent = Start-Process -FilePath $target -ArgumentList $quoted -PassThru -Wait
        if ($parent.ExitCode -ne 0) { throw "Locked parent executable failed with exit code $($parent.ExitCode)" }
        if (!(Test-Path -LiteralPath $pidFile)) { throw "Parent executable did not report helper PID" }
        $helperPid = [int][System.IO.File]::ReadAllText($pidFile)
        $deadline = (Get-Date).AddSeconds(30)
        while ((Get-Process -Id $helperPid -ErrorAction SilentlyContinue) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 100 }
        if (Get-Process -Id $helperPid -ErrorAction SilentlyContinue) { throw "Helper process timed out" }
        if (!(Test-Path -LiteralPath $result)) { throw "Helper did not write its result file" }
        $status = Get-Content -LiteralPath $result -Raw | ConvertFrom-Json
        if ($status.status -ne "success" -or $status.action -ne $action) { throw "Helper reported failure: $($status | ConvertTo-Json -Compress)" }
        if (Test-Path -LiteralPath $ready) { throw "Helper did not remove its readiness marker" }
    }

    $stage = Join-Path $root "install-stage.exe"
    Copy-Item -LiteralPath $newParent -Destination $stage
    Invoke-HelperAfterParentExit "install" $stage
    if ((& $target --version) -ne "new") { throw "Windows helper did not install the new executable image" }
    if ((Get-FileHash -LiteralPath $backup -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $oldParent -Algorithm SHA256).Hash) {
        throw "Windows helper did not preserve the previous executable image"
    }
    Write-Host "PASS: helper replaced a running/locked executable after parent exit and retained backup"

    $rollbackStage = Join-Path $root "rollback-stage.exe"
    Copy-Item -LiteralPath $backup -Destination $rollbackStage
    Invoke-HelperAfterParentExit "rollback" $rollbackStage
    if ((& $target --version) -ne "old") { throw "Windows helper did not restore the previous executable image" }
    $failedCopy = Join-Path $root "failed.exe"
    Copy-Item -LiteralPath "$target.failed" -Destination $failedCopy
    if ((& $failedCopy --version) -ne "new") { throw "Rollback did not preserve the replaced executable image" }
    if (Test-Path -LiteralPath $backup) { throw "Rollback did not consume previous-version backup" }
    Write-Host "PASS: helper restored old executable and preserved the failed version"
}
finally {
    Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
}
