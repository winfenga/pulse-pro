#!/bin/bash
# FX-13/15 编辑器机位补拍：#sec-editor 锚点滚到编辑器区
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/docs
U='http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&layout=layouts%2Fbigscreen-layout.json&fx=cinematic#sec-editor'
/snap/bin/chromium --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
  --window-size=1600,2600 --timeout=9000 --virtual-time-budget=12000 \
  --screenshot="$D/shot-verify-fx13-topo-light.png" "$U" 2>&1 | tail -1
U2='http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&layout=layouts%2Fgame-layout.json&fx=cinematic#sec-editor'
/snap/bin/chromium --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
  --window-size=1600,2600 --timeout=9000 --virtual-time-budget=12000 \
  --screenshot="$D/shot-verify-fx15-heat-light.png" "$U2" 2>&1 | tail -1
echo FX1315_SHOT_DONE
