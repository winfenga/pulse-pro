#!/usr/bin/env bash
# m7-shots.sh：Windows 实例（pulsed.exe :8450）前端截图存证（亮/暗 + 编辑器机位）。
# 前置：Windows 侧 pulsed.exe 已起；WSL chromium 用宿主默认网关访问 Windows 端口。
set -u
P=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
# NAT 模式（.wslconfig mirrored 已撤，§6.16④）：Windows 宿主 = WSL 默认网关；
# 前置：防火墙「PulsePro pulsed 8450」Allow 规则在（pulsed.exe 的 Block 规则需禁用）
GW=$(ip route | awk '/default/ {print $3}')
echo "GW=$GW"
shoot() { # $1=theme $2=query $3=outfile
  /snap/bin/chromium --headless=new --no-sandbox --disable-gpu \
    --virtual-time-budget=9000 --window-size=1600,1000 \
    --screenshot="$P/docs/$3" "http://$GW:8450/?token=wintest&theme=$1$2" 2>/dev/null
  echo "shot $3"
}
shoot light "" shot-verify-m7-windows-light.png
shoot dark "" shot-verify-m7-windows-dark.png
shoot light "&edit=1&layout=layouts%2Fgame-layout.json" shot-verify-m7-windows-editor-game.png
ls -l --time-style=+%H:%M "$P"/docs/shot-verify-m7-*
