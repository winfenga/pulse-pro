#!/bin/bash
# tools/shoot.sh — WSL 内 headless 截图存证（HANDOVER §7 的脚本化版本）。
# 前置：双实例已起（mock :8420 / linux :8421）。用法：bash tools/shoot.sh
# 产物：docs/shot-verify-{mock,linux}-{light,dark}.png
set -u
ROOT=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
D=$ROOT/docs
shot() { # shot <out.png> <url>
  /snap/bin/chromium --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
    --window-size=1600,1000 --timeout=7000 --virtual-time-budget=9000 \
    --screenshot="$D/$1" "$2" 2>&1 | tail -1
}
shot shot-verify-mock-light.png 'http://127.0.0.1:8420/?token=demo1234'
shot shot-verify-mock-dark.png  'http://127.0.0.1:8420/?token=demo1234&theme=dark'
shot shot-verify-linux-light.png 'http://127.0.0.1:8421/?token=wsltest'
shot shot-verify-linux-dark.png  'http://127.0.0.1:8421/?token=wsltest&theme=dark'
# M4 编辑器机位（?edit=1 / ?layout=；theme 显式指定，防 headless 主题竞态）
shot shot-verify-editor-light.png 'http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light'
shot shot-verify-editor-game.png  'http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&layout=layouts%2Fgame-layout.json'
# M2 全页存证（归因堆叠 + 告警条 + 多维进程表；加高窗口以纳入首屏以下区块）
shotM2() {
  /snap/bin/chromium --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
    --window-size=1600,1700 --timeout=9000 --virtual-time-budget=11000 \
    --screenshot="$D/$1" "$2" 2>&1 | tail -1
}
shotM2 shot-verify-m2-mock-light.png  'http://127.0.0.1:8420/?token=demo1234&theme=light'
shotM2 shot-verify-m2-alerts-light.png 'http://127.0.0.1:8422/?token=demo1234&theme=light'
shotM2 shot-verify-m2-linux-light.png 'http://127.0.0.1:8421/?token=wsltest&theme=light'
ls -l "$D"/shot-verify-*.png
