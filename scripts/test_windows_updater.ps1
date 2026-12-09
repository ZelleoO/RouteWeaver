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

    $stage = Join-Path $root "install-stage.exe"
    Copy-Item -LiteralPath $newParent -Destination $stage
    Invoke-ParentUpdater "install" $stage
    if ((& $target --version) -ne "new") { throw "Windows self-update did not install the new executable image" }
    if ((Get-FileHash -LiteralPath $backup -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $oldParent -Algorithm SHA256).Hash) {
        throw "Windows self-update did not preserve the previous executable image"
    }
    Write-Host "PASS: production updater.Install replaced a running/locked executable and retained backup"

    Invoke-ParentUpdater "rollback" ""
    if ((& $target --version) -ne "old") { throw "Windows self-update rollback did not restore the previous executable image" }
    $failedCopy = Join-Path $root "failed.exe"
    Copy-Item -LiteralPath "$target.failed" -Destination $failedCopy
    if ((& $failedCopy --version) -ne "new") { throw "Rollback did not preserve the replaced executable image" }
    if (Test-Path -LiteralPath $backup) { throw "Rollback did not consume previous-version backup" }
    Write-Host "PASS: production updater.Rollback restored old executable and preserved failed version"
}
finally {
    Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
}
