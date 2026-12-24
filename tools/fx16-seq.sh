#!/bin/bash
# FX-16 细粒度采样：2.2s–5s 每 400ms dump，打印首卡 num 的 class 属性
set -u
U='http://127.0.0.1:8420/?token=demo1234&bigscreen=1&fx=cinematic&theme=light&fxdemo=1'
for B in 2200 2600 3000 3400 3800 4200 4600 5000; do
  /snap/bin/chromium --headless=new --no-sandbox --disable-gpu --virtual-time-budget=$B \
    --dump-dom "$U" 2>/dev/null | grep -o '<span class="num"[^>]*>' | head -1 | sed "s/^/budget=$B /"
done
echo FX16_SEQ_DONE