# pkb-wix.ps1 - M8 MSI build + real install/remove roundtrip (candle/light + msiexec).
# NOTE: ASCII comments only - WinPS 5.1 reads BOM-less UTF-8 as ANSI; a GBK-swallowed
# newline would merge the next line into the comment (bit us with $P empty).
$ErrorActionPreference = 'Stop'
$P = 'C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro'
$W = "$P\tools\wix311"
$V = '0.8.0'

# 0) yield: stop+delete manual PulsePro service (8451); MSI takes the name over.
sc.exe stop PulsePro 2>$null | Out-Null
for ($i = 0; $i -lt 40; $i++) {
    Start-Sleep 1
    $q = sc.exe query PulsePro | Out-String
    if ($q -match 'STATE\s+:\s+1') { break }
}
for ($j = 0; $j -lt 5; $j++) {
    $d = sc.exe delete PulsePro | Out-String
    if ($d -match 'SUCCESS') { break }
    Start-Sleep 1
}
# residual firewall rules from earlier rounds (netsh delete by name until gone).
for ($k = 0; $k -lt 5; $k++) {
    $n = (Get-NetFirewallRule -DisplayName 'Pulse Pro' -ErrorAction SilentlyContinue | Measure-Object).Count
    if ($n -eq 0) { break }
    netsh advfirewall firewall delete rule name="Pulse Pro" | Out-Null
    Start-Sleep 1
}
Remove-Item 'C:\Windows\Temp\pp-probe.log' -ErrorAction SilentlyContinue

# 1) candle + light.
# wixobj via NTFS temp: drvfs .wixobj visibility flaky for light (LGHT0103 on existing file).
& "$W\candle.exe" "$P\packaging\wix\pulse-pro.wxs" -ext "$W\WixUtilExtension.dll" -arch x64 -out "$env:TEMP\pp.wixobj" 2>&1 | Select-Object -Last 6
if ($LASTEXITCODE -ne 0) { throw "candle failed" }
# light resolves File Source relative to ITS cwd (not the wxs dir) -> cwd = packaging\wix.
Push-Location "$P\packaging\wix"
& "$W\light.exe" "$env:TEMP\pp.wixobj" -ext "$W\WixUtilExtension.dll" `
    -out "$P\dist\pulse-pro-$V-x64.msi" 2>&1 | Select-Object -Last 6
if ($LASTEXITCODE -ne 0) { throw "light failed" }
Pop-Location
Get-Item "$P\dist\pulse-pro-$V-x64.msi" | Select-Object Name, Length

# 2) install roundtrip.
& msiexec.exe '/i' "$P\dist\pulse-pro-$V-x64.msi" '/qn' '/norestart' '/L*V' "$P\dist\msi-install.log" | Out-Null
Write-Host "msiexec install exit=$LASTEXITCODE"
# service start is async: poll healthz up to 20 s.
$hz = $null
for ($i = 0; $i -lt 20; $i++) {
    Start-Sleep 1
    try { $hz = (Invoke-WebRequest -Uri 'http://127.0.0.1:8420/healthz' -UseBasicParsing -TimeoutSec 2).Content; break } catch {}
}
Write-Host "healthz after install: $hz"
# Write-Host strings (not pipeline objects): harness capture reorders table chunks.
$q = sc.exe query PulsePro | Out-String
Write-Host ("sc state: " + (($q | Select-String 'STATE\s*:\s*\d+').Matches.Value -join ','))
$fw = @(Get-NetFirewallRule -DisplayName 'Pulse Pro' -ErrorAction SilentlyContinue)
Write-Host ("fw rules after install: " + $fw.Count + " enabled=" + (@($fw | Where-Object Enabled -eq 'True').Count))
Write-Host "=== probe log (install phase) ==="
Get-Content 'C:\Windows\Temp\pp-probe.log' -ErrorAction SilentlyContinue

# 3) remove roundtrip.
& msiexec.exe '/x' "$P\dist\pulse-pro-$V-x64.msi" '/qn' '/norestart' '/L*V' "$P\dist\msi-remove.log" | Out-Null
Write-Host "msiexec remove exit=$LASTEXITCODE"
Start-Sleep 3
$q2 = sc.exe query PulsePro 2>&1 | Out-String
Write-Host ("sc state after remove: " + (($q2 | Select-String 'STATE\s*:\s*\d+|FAILED\s*1060').Matches.Value -join ','))
Write-Host ("firewall rules left: " + (Get-NetFirewallRule -DisplayName 'Pulse Pro' -ErrorAction SilentlyContinue | Measure-Object).Count)
Test-Path 'C:\Program Files\PulsePro\pulsed.exe'
Write-Host "=== probe log (remove phase appended) ==="
Get-Content 'C:\Windows\Temp\pp-probe.log' -ErrorAction SilentlyContinue
