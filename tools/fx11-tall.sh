#!/bin/bash
# FX-11 机位全页排查：高窗口截图 + mid-row DOM 检查
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/docs
U='http://127.0.0.1:8420/?token=demo1234&fx=cinematic&theme=light&fxdemo=1'
/snap/bin/chromium --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
  --window-size=1600,2400 --timeout=9000 --virtual-time-budget=9000 \
  --screenshot="$D/shot-tall-fx11.png" "$U" 2>&1 | tail -1
/snap/bin/chromium --headless=new --no-sandbox --disable-gpu --virtual-time-budget=9000 \
  --dump-dom "$U" 2>/dev/null > /tmp/fx11-dom.html
echo "== mid-row markup =="
grep -o 'class="mid-row".\{0,220\}' /tmp/fx11-dom.html | head -1
echo "== chart canvas in DOM: $(grep -c 'id="chart-cpu"' /tmp/fx11-dom.html)"
echo "== ripple count: $(grep -c 'fx-ripple' /tmp/fx11-dom.html)"
echo FX11_TALL_DONE