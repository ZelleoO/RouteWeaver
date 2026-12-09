param(
    [Parameter(Mandatory=$true)][string]$HelperPath,
    [Parameter(Mandatory=$true)][string]$Action,
    [Parameter(Mandatory=$true)][string]$Target,
    [Parameter(Mandatory=$true)][string]$Staged,
    [Parameter(Mandatory=$true)][string]$Backup,
    [Parameter(Mandatory=$true)][string]$Result,
    [Parameter(Mandatory=$true)][string]$HelperPidFile,
    [Parameter(Mandatory=$true)][string]$ReadyPath,
    [Parameter(Mandatory=$true)][string]$Digest
)
$helperArgs = @($Action, [string]$PID, $Target, $Staged, $Backup, $Result, $ReadyPath, $Digest)
$quotedArgs = ($helperArgs | ForEach-Object { '"' + $_.Replace('"','""') + '"' }) -join " "
$helper = Start-Process -FilePath $HelperPath -ArgumentList $quotedArgs -PassThru -WindowStyle Hidden
[System.IO.File]::WriteAllText($HelperPidFile, [string]$helper.Id)
$deadline = (Get-Date).AddSeconds(10)
while (!(Test-Path -LiteralPath $ReadyPath) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 50 }
if (!(Test-Path -LiteralPath $ReadyPath)) { throw "Helper did not acquire the parent process handle" }
