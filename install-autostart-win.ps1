param(
    [switch]$Uninstall
)

$ErrorActionPreference = "Stop"
$TaskName = "AnyDaskHost"
$RepoDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$ExePath = Join-Path $RepoDir "bin\anydask-host.exe"
$LogDir = Join-Path $env:USERPROFILE ".anydask"
$WatchdogPath = Join-Path $LogDir "run-watchdog.ps1"

if ($Uninstall) {
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue
    Get-Process -Name "anydask-host" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
    Write-Output "Auto-start '$TaskName' removido com sucesso."
    exit 0
}

if (-not (Test-Path $ExePath)) {
    Write-Output "Compilando bin\anydask-host.exe..."
    Push-Location (Join-Path $RepoDir "host")
    go build -o ..\bin\anydask-host.exe .\cmd\anydask-host
    Pop-Location
}

New-Item -ItemType Directory -Force -Path $LogDir | Out-Null

# Small watchdog wrapper: keeps AnyDask alive in the interactive desktop session with clean UTF-8 logs
$watchdogCode = @"
`$ErrorActionPreference = 'Continue'
`$exe = '$ExePath'
`$log = '$LogDir\host.log'
while (`$true) {
    [System.IO.File]::AppendAllText(`$log, "`r`n[" + (Get-Date -Format 'yyyy-MM-dd HH:mm:ss') + "] Iniciando AnyDask Host...`r`n", [System.Text.Encoding]::UTF8)
    cmd.exe /c "`"`$exe`" >> `"`$log`" 2>&1"
    Start-Sleep -Seconds 2
}
"@
Set-Content -Path $WatchdogPath -Value $watchdogCode -Encoding UTF8

# Stop any older instance before registering
Get-Process -Name "anydask-host" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue

$action = New-ScheduledTaskAction -Execute "powershell.exe" -Argument "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$WatchdogPath`""
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$settings = New-ScheduledTaskSettingsSet `
    -AllowStartIfOnBatteries `
    -DontStopIfGoingOnBatteries `
    -ExecutionTimeLimit ([TimeSpan]::Zero) `
    -RestartCount 999 `
    -RestartInterval (New-TimeSpan -Minutes 1) `
    -MultipleInstances IgnoreNew
$principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType Interactive -RunLevel Limited

Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger -Settings $settings -Principal $principal -Force | Out-Null
Start-ScheduledTask -TaskName $TaskName

Write-Output "AnyDask configurado para iniciar automaticamente no logon do Windows (sessao interativa, anti-sleep ativo)."
Write-Output "Logs em: $LogDir\host.log"
Write-Output "Para remover no futuro: .\install-autostart-win.ps1 -Uninstall"
