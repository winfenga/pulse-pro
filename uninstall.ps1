# uninstall.ps1 - Windows uninstall (M8 / E.4 / acceptance E "no residue"):
#   Windows service + tray startup shortcut + firewall rule + data dirs + binary fallback.
# ASCII comments only: WinPS 5.1 reads BOM-less UTF-8 as ANSI/GBK; a GBK-swallowed
# newline merges the next line into the comment (bit us in pkb-wix.ps1 first).
# Usage: powershell -ExecutionPolicy Bypass -File uninstall.ps1 [-KeepData]
param([switch]$KeepData)
$ErrorActionPreference = 'SilentlyContinue'

# 1) Windows service (registered via -service form as PulsePro).
$svc = Get-Service -Name PulsePro
if ($svc) {
    Stop-Service -Name PulsePro -Force
    sc.exe delete PulsePro | Out-Null
    Write-Host "service PulsePro deleted"
}

# 2) Tray startup shortcut (Startup folder).
$lnk = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs\Startup\Pulse Pro.lnk'
if (Test-Path $lnk) { Remove-Item $lnk -Force; Write-Host "startup shortcut deleted" }

# 3) Firewall inbound rules named Pulse Pro (installer / manual script added).
$fw = @(Get-NetFirewallRule -DisplayName 'Pulse Pro*')
foreach ($r in $fw) { Remove-NetFirewallRule -Name $r.Name; Write-Host ("fw rule deleted: " + $r.DisplayName) }

# 4) Data dirs: user dirs + the MSI service dir %ProgramData%\Pulse.
if (-not $KeepData) {
    foreach ($d in @((Join-Path $env:USERPROFILE '.local\share\pulse'), (Join-Path $env:LOCALAPPDATA 'Pulse'), (Join-Path $env:ProgramData 'Pulse'))) {
        if (Test-Path $d) { Remove-Item $d -Recurse -Force; Write-Host ("data dir deleted: " + $d) }
    }
} else {
    Write-Host "data dirs kept (-KeepData)"
}

# 5) Binary fallback: portable ZIP / scoop / choco install pulsed.exe in their own
#    location; clean whatever is on PATH. MSI dir is handled by msiexec /x itself.
$bin = (Get-Command pulsed.exe).Source
if ($bin) { Remove-Item $bin -Force; Write-Host ("binary deleted: " + $bin) }
Write-Host "uninstall done"
