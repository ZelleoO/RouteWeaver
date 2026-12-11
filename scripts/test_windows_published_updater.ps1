param(
    [Parameter(Mandatory = $true)][string]$Repository,
    [Parameter(Mandatory = $true)][string]$OldVersion,
    [Parameter(Mandatory = $true)][string]$TargetVersion,
    [Parameter(Mandatory = $true)][string]$OldArchive,
    [Parameter(Mandatory = $true)][string]$TargetArchive,
    [Parameter(Mandatory = $true)][string]$HarnessPath
)

$ErrorActionPreference = "Stop"
if ($env:OS -ne "Windows_NT") { throw "This acceptance test must run on Windows" }

$root = Join-Path $env:TEMP ("routeweaver-published-updater-" + [guid]::NewGuid().ToString("N"))
$oldExtract = Join-Path $root "old"
$newExtract = Join-Path $root "new"
$install = Join-Path $root "install"
$success = $false
if ($env:GITHUB_ENV) { Add-Content -LiteralPath $env:GITHUB_ENV -Value "ROUTEWEAVER_ACCEPTANCE_WORKSPACE=$root" }
New-Item -ItemType Directory -Path $oldExtract, $newExtract, $install -Force | Out-Null

function Get-ArchiveRoot([string]$base, [string]$version) {
    return Join-Path $base ("routeweaver-" + $version + "-windows-amd64")
}

function Get-RouteWeaverVersion([string]$path) {
    $output = & $path version
    if ($LASTEXITCODE -ne 0) { throw "RouteWeaver version command failed: $path" }
    return [string]($output | Select-Object -First 1)
}

function Get-SharedFileSha256([string]$path) {
    # Permit concurrent rename/delete while hashing. FileShare.Read alone can
    # keep a Windows image from being replaced by MoveFileExW.
    $share = [System.IO.FileShare]::ReadWrite -bor [System.IO.FileShare]::Delete
    $stream = [System.IO.File]::Open($path, [System.IO.FileMode]::Open, [System.IO.FileAccess]::Read, $share)
    $sha256 = [System.Security.Cryptography.SHA256]::Create()
    try {
        $digest = $sha256.ComputeHash($stream)
        return [BitConverter]::ToString($digest).Replace("-", "").ToLowerInvariant()
    }
    finally {
        $sha256.Dispose()
        $stream.Dispose()
    }
}

function Wait-ForPair([string]$cli, [string]$helper, [string]$expectedVersion, [string]$expectedCliHash, [string]$expectedHelperHash, [switch]$RequirePreviousBackupsRemoved) {
    $deadline = (Get-Date).AddSeconds(90)
    $journalPath = "${cli}.update-transaction.json"
    $cliBackupPath = "${cli}.previous"
    $helperBackupPath = "${helper}.previous"
    $lastCliHash = "<not-read>"
    $lastHelperHash = "<not-read>"
    $lastError = ""
    do {
        try {
            # Never execute the CLI while the Helper may still be replacing it.
            # Starting the executable during this window can hold an image
            # section open and make MoveFileExW fail with ERROR_ACCESS_DENIED.
            $lastCliHash = (Get-SharedFileSha256 $cli)
            $lastHelperHash = (Get-SharedFileSha256 $helper)
            $journalClean = !(Test-Path -LiteralPath $journalPath)
            $backupsClean = !$RequirePreviousBackupsRemoved -or (
                !(Test-Path -LiteralPath $cliBackupPath) -and
                !(Test-Path -LiteralPath $helperBackupPath)
            )
            if ($lastCliHash -eq $expectedCliHash -and $lastHelperHash -eq $expectedHelperHash -and $journalClean -and $backupsClean) {
                return
            }
        }
        catch {
            # The helper may temporarily hold, move or replace one of the files.
            $lastError = $_.Exception.Message
        }
        Start-Sleep -Milliseconds 250
    } while ((Get-Date) -lt $deadline)

    $resultPath = "${cli}.update-result.json"
    $journal = if (Test-Path -LiteralPath $journalPath) { Get-Content -LiteralPath $journalPath -Raw } else { "<absent>" }
    $result = if (Test-Path -LiteralPath $resultPath) { Get-Content -LiteralPath $resultPath -Raw } else { "<absent>" }
    $helperProcesses = @(Get-Process -Name "routeweaver-update-helper" -ErrorAction SilentlyContinue | ForEach-Object { "$($_.Id)" })
    $details = [ordered]@{
        expectedVersion = $expectedVersion
        expectedCLIHash = $expectedCliHash
        observedCLIHash = $lastCliHash
        expectedHelperHash = $expectedHelperHash
        observedHelperHash = $lastHelperHash
        lastError = $lastError
        helperProcesses = $helperProcesses
        previousCLIBackupExists = Test-Path -LiteralPath $cliBackupPath
        previousHelperBackupExists = Test-Path -LiteralPath $helperBackupPath
        journal = $journal
        result = $result
    } | ConvertTo-Json -Compress -Depth 6
    throw "Timed out waiting for the CLI/Helper pair $expectedVersion; diagnostics=$details"
}

try {
    Expand-Archive -LiteralPath $OldArchive -DestinationPath $oldExtract -Force
    Expand-Archive -LiteralPath $TargetArchive -DestinationPath $newExtract -Force
    $oldRoot = Get-ArchiveRoot $oldExtract $OldVersion
    $newRoot = Get-ArchiveRoot $newExtract $TargetVersion
    $oldCli = Join-Path $oldRoot "routeweaver.exe"
    $oldHelper = Join-Path $oldRoot "routeweaver-update-helper.exe"
    $newCli = Join-Path $newRoot "routeweaver.exe"
    $newHelper = Join-Path $newRoot "routeweaver-update-helper.exe"
    foreach ($path in @($oldCli, $oldHelper, $newCli, $newHelper)) {
        if (!(Test-Path -LiteralPath $path)) { throw "Required published executable is missing: $path" }
    }

    $targetCli = Join-Path $install "routeweaver.exe"
    $targetHelper = Join-Path $install "routeweaver-update-helper.exe"
    Copy-Item -LiteralPath $oldCli -Destination $targetCli
    Copy-Item -LiteralPath $oldHelper -Destination $targetHelper

    $oldCliHash = (Get-FileHash -LiteralPath $oldCli -Algorithm SHA256).Hash.ToLowerInvariant()
    $oldHelperHash = (Get-FileHash -LiteralPath $oldHelper -Algorithm SHA256).Hash.ToLowerInvariant()
    $newCliHash = (Get-FileHash -LiteralPath $newCli -Algorithm SHA256).Hash.ToLowerInvariant()
    $newHelperHash = (Get-FileHash -LiteralPath $newHelper -Algorithm SHA256).Hash.ToLowerInvariant()

    if ((Get-RouteWeaverVersion $targetCli) -ne "RouteWeaver $OldVersion") {
        throw "The previous published CLI did not start with its expected version"
    }
    if ((Get-FileHash -LiteralPath $targetHelper -Algorithm SHA256).Hash.ToLowerInvariant() -ne $oldHelperHash) {
        throw "The previous published Helper was not staged exactly"
    }

    Write-Host "Starting production updater: $OldVersion -> $TargetVersion"
    & $HarnessPath $Repository $TargetVersion $OldVersion $targetCli
    if ($LASTEXITCODE -ne 0) { throw "Production updater acceptance harness failed with exit code $LASTEXITCODE" }

    # The helper is a separate process and completes only after the harness exits.
    Wait-ForPair $targetCli $targetHelper $TargetVersion $newCliHash $newHelperHash
    if ((Get-FileHash -LiteralPath $targetCli -Algorithm SHA256).Hash.ToLowerInvariant() -ne $newCliHash) {
        throw "Installed CLI does not match the published target archive"
    }
    if ((Get-FileHash -LiteralPath "${targetCli}.previous" -Algorithm SHA256).Hash.ToLowerInvariant() -ne $oldCliHash) {
        throw "Previous CLI backup does not match the original published binary"
    }
    if ((Get-FileHash -LiteralPath "${targetHelper}.previous" -Algorithm SHA256).Hash.ToLowerInvariant() -ne $oldHelperHash) {
        throw "Previous Helper backup does not match the original published binary"
    }
    if (Test-Path -LiteralPath "${targetCli}.update-transaction.json") {
        throw "Install transaction journal was not cleaned after commit"
    }
    Write-Host "PASS: published prerelease installed with the exact provenance-verified CLI/Helper pair and retained both backups"

    $rollbackOutput = & $targetCli rollback-self-update
    Write-Host "Published CLI rollback command output: $rollbackOutput"
    if ($LASTEXITCODE -ne 0) { throw "Published CLI rollback command failed: $rollbackOutput" }
    Wait-ForPair $targetCli $targetHelper $OldVersion $oldCliHash $oldHelperHash -RequirePreviousBackupsRemoved
    if ((Get-FileHash -LiteralPath $targetCli -Algorithm SHA256).Hash.ToLowerInvariant() -ne $oldCliHash) {
        throw "Rollback did not restore the exact previous published CLI"
    }
    if ((Test-Path -LiteralPath "${targetCli}.previous") -or (Test-Path -LiteralPath "${targetHelper}.previous")) {
        throw "Rollback did not consume both previous-version backups"
    }
    if (Test-Path -LiteralPath "${targetCli}.update-transaction.json") {
        throw "Rollback transaction journal was not cleaned after commit"
    }
    Write-Host "PASS: published CLI rollback restored the exact previous CLI/Helper pair and consumed both backups"
    $success = $true
}
finally {
    if ($success) {
        Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
    } else {
        Write-Warning "Acceptance workspace preserved for diagnosis: $root"
    }
}
