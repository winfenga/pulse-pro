# candle52.ps1 — 变量探针 + Join-Path 版 candle 5.1 测试。
$P = 'C:\Users\wfsyb\Documents\deepseek-harness\default-workspace\pulse-pro'
Write-Host "P=[$P]"
$W = Join-Path $P 'tools\wix311'
Write-Host "W=[$W]"
$c = Join-Path $W 'candle.exe'
$x = Join-Path $P 'packaging\wix\pulse-pro.wxs'
$e = Join-Path $W 'WixUtilExtension.dll'
& $c $x -ext $e -arch x64 *> $null
Write-Host "exit=$LASTEXITCODE"