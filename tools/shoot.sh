#!/bin/bash
# tools/shoot.sh — WSL 内 headless 截图存证（HANDOVER §7 的脚本化版本）。
# 前置：双实例已起（mock :8420 / linux :8421）。用法：bash tools/shoot.sh
# 产物：docs/shot-verify-{mock,linux}-{light,dark}.png
set -u
ROOT=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
D=$ROOT/docs
shot() { # shot <out.png> <url>
  /snap/bin/chromium --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
    --window-size=1600,1000 --timeout=7000 \
    --screenshot="$D/$1" "$2" 2>&1 | tail -1
}
shot shot-verify-mock-light.png 'http://127.0.0.1:8420/?token=demo1234'
shot shot-verify-mock-dark.png  'http://127.0.0.1:8420/?token=demo1234&theme=dark'
shot shot-verify-linux-light.png 'http://127.0.0.1:8421/?token=wsltest'
shot shot-verify-linux-dark.png  'http://127.0.0.1:8421/?token=wsltest&theme=dark'
# M4 编辑器机位（?edit=1 / ?layout=；theme 显式指定，防 headless 主题竞态）
shot shot-verify-editor-light.png 'http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light'
shot shot-verify-editor-game.png  'http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&layout=layouts%2Fgame-layout.json'
ls -l "$D"/shot-verify-*.png
