# chocolateyUninstall.ps1 - Pulse Pro (M8 N4 draft). Uninstall-ChocolateyPackage
# with the MSI type re-runs msiexec /x on the cached asset: remove CAs stop+delete
# the service and drop the firewall rule; files go with the package.
$packageName = 'pulse-pro'
$installerType = 'msi'
$silentArgs = '/qn /norestart'
$url = 'https://github.com/pulse-pro/pulse-pro/releases/download/v0.8.0/pulse-pro-0.8.0-x64.msi'
$checksum = '7812B08B22CEB8EBFFD81F854A6A1D46BF4EDBDF2D8E6CFD0FAAD1AC1A57AFE9'
$checksumType = 'sha256'

$msiparams = @{
    PackageName  = $packageName
    FileType     = $installerType
    SilentArgs   = $silentArgs
    Url          = $url
    Checksum     = $checksum
    ChecksumType = $checksumType
}
Uninstall-ChocolateyPackage @msiparams
