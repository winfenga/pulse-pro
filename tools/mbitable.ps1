# mbitable.ps1 - dump MSI ServiceInstall/ServiceControl tables via COM (ASCII comments: PS5.1 ANSI).
$P = 'C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro'
$msi = "$P\dist\pulse-pro-0.8.0-x64.msi"
$iw = New-Object -ComObject WindowsInstaller.Installer
$db = $iw.OpenDatabase($msi, 0)
foreach ($t in @('ServiceInstall', 'ServiceControl')) {
    Write-Host "=== ${t}:"
    $v = $db.OpenView("SELECT * FROM $t")
    $v.Execute($null)
    $rows = 0
    while ($true) {
        $r = $v.Fetch()
        if ($null -eq $r) { break }
        $rows++
        $vals = @()
        for ($i = 1; $i -le 20; $i++) {
            try { $vals += ("[{0}]{1}" -f $i, $r.Data($i)) } catch { break }
        }
        Write-Host ("row: " + ($vals -join ' '))
    }
    Write-Host "rows=$rows"
}