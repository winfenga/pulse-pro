# candle51.ps1 — WinPS 5.1 下 candle 退出码单测（隔离脚本失败）。
$P = 'C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro'
$W = "$P\tools\wix311"
& "$W\candle.exe" "$P\packaging\wix\pulse-pro.wxs" -ext "$W\WixUtilExtension.dll" -arch x64 *> $null
Write-Host "exit=$LASTEXITCODE"