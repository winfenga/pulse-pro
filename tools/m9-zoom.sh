#!/usr/bin/env bash
# tools/m9-zoom.sh — 2x 设备缩放拍编辑器 gauge 区（Flame Bar 视觉确认）
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
S=/snap/bin/chromium
$S --headless=new --no-sandbox --disable-gpu --hide-scrollbars --force-device-scale-factor=2 \
  --window-size=800,500 --timeout=7000 --virtual-time-budget=9000 \
  --screenshot="$D/docs/shot-m9-flame-zoom.png" \
  'http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&layout=layouts%2Fgame-layout.json&fx=cinematic&bartexture=flame&top=4140' 2>&1 | tail -1
ls -l "$D/docs/shot-m9-flame-zoom.png"