#!/bin/bash
# FX-16 时间序列采样：不同虚拟预算下 dump，数 fx-flip 类 + 记录首卡 data-v
set -u
U='http://127.0.0.1:8420/?token=demo1234&bigscreen=1&fx=cinematic&theme=light&fxdemo=1'
for B in 3000 5000 7000 9000 11000 13000; do
  /snap/bin/chromium --headless=new --no-sandbox --disable-gpu --virtual-time-budget=$B \
    --dump-dom "$U" 2>/dev/null > /tmp/fx16-t.html
  N=$(grep -c 'fx-flip' /tmp/fx16-t.html)
  V=$(grep -o 'data-key="cpu.total.util" data-v="[^"]*"' /tmp/fx16-t.html | head -1)
  echo "budget=$B fx-flip=$N $V"
done
echo FX16_TS_DONE