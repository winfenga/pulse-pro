# uninstall.ps1 — Windows 卸载（M8 / E.4 / 验收 E「无残留」）：服务 + 自启项 + 防火墙规则 + 数据目录。
# 用法：powershell -ExecutionPolicy Bypass -File uninstall.ps1 [-KeepData]
param([switch]$KeepData)
$ErrorActionPreference = 'SilentlyContinue'

# 1) Windows 服务（-service 形态注册的 PulsePro）
$svc = Get-Service -Name PulsePro
if ($svc) {
    Stop-Service -Name PulsePro -Force
    sc.exe delete PulsePro | Out-Null
    Write-Host "已删服务 PulsePro"
}

# 2) 托盘自启项（启动文件夹快捷方式）
$lnk = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs\Startup\Pulse Pro.lnk'
if (Test-Path $lnk) { Remove-Item $lnk -Force; Write-Host "已删自启项 Pulse Pro.lnk" }

# 3) 防火墙入站规则（安装器/脚本加的 Pulse Pro 规则）
$fw = Get-NetFirewallRule -DisplayName 'Pulse Pro*'
foreach ($r in $fw) { Remove-NetFirewallRule -Name $r.Name; Write-Host "已删防火墙规则 $($r.DisplayName)" }

# 4) 数据目录（默认 ~/.local/share/pulse 与 %LOCALAPPDATA%\Pulse 两处都查）
if (-not $KeepData) {
    foreach ($d in @((Join-Path $env:USERPROFILE '.local\share\pulse'), (Join-Path $env:LOCALAPPDATA 'Pulse'))) {
        if (Test-Path $d) { Remove-Item $d -Recurse -Force; Write-Host "已删数据目录 $d" }
    }
} else {
    Write-Host "数据目录保留（-KeepData）"
}

# 5) 二进制本体（便携 ZIP / scoop / choco 各装到各自位置，这里只清 PATH 上的 pulsed.exe 兜底）
$bin = (Get-Command pulsed.exe).Source
if ($bin) { Remove-Item $bin -Force; Write-Host "已删 $bin" }
Write-Host "卸载完成"