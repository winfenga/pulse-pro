# mbitable2.ps1 - explicit-column dump of service tables (ASCII comments).
$P = 'C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro'
$msi = "$P\dist\pulse-pro-0.8.0-x64.msi"
$iw = New-Object -ComObject WindowsInstaller.Installer
$db = $iw.OpenDatabase($msi, 0)
$v = $db.OpenView("SELECT Name, Type, Start, ErrorControl, Arguments, DisplayName, ServiceType, StartName FROM ServiceInstall")
try { $v.Execute($null) } catch { Write-Host "SI open fail: $_" }
while ($true) {
    $r = $v.Fetch()
    if ($null -eq $r) { break }
    Write-Host ("SI: " + $r.Data(1) + " | " + $r.Data(2) + " | " + $r.Data(3) + " | " + $r.Data(4) + " | " + $r.Data(5) + " | " + $r.Data(6) + " | " + $r.Data(7) + " | " + $r.Data(8))
}
$v2 = $db.OpenView("SELECT Name, Event, Wait, Argument FROM ServiceControl")
try { $v2.Execute($null) } catch { Write-Host "SC open fail: $_" }
while ($true) {
    $r = $v2.Fetch()
    if ($null -eq $r) { break }
    Write-Host ("SC: " + $r.Data(1) + " | " + $r.Data(2) + " | " + $r.Data(3) + " | " + $r.Data(4))
}