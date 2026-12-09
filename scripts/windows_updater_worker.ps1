param(
    [Parameter(Mandatory=$true)][string]$HelperPath,
    [Parameter(Mandatory=$true)][string]$Action,
    [Parameter(Mandatory=$true)][string]$Target,
    [Parameter(Mandatory=$true)][string]$Staged,
    [Parameter(Mandatory=$true)][string]$Backup,
    [Parameter(Mandatory=$true)][string]$Result,
    [Parameter(Mandatory=$true)][string]$HelperPidFile
)
$helper = Start-Process -FilePath $HelperPath -ArgumentList @(
    $Action, [string]$PID, $Target, $Staged, $Backup, $Result
) -PassThru -WindowStyle Hidden
[System.IO.File]::WriteAllText($HelperPidFile, [string]$helper.Id)
