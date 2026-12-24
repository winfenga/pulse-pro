#!/bin/bash
# FX-16 调试：bigscreen+fxdemo 下 dump DOM，看翻页类与 num 元素
set -u
U='http://127.0.0.1:8420/?token=demo1234&bigscreen=1&fx=cinematic&theme=light&fxdemo=1'
/snap/bin/chromium --headless=new --no-sandbox --disable-gpu --enable-logging=stderr --v=0 \
  --virtual-time-budget=12000 --dump-dom "$U" 2>/tmp/fx16-err.log > /tmp/fx16-dom.html
echo "== fx-flip count: $(grep -c 'fx-flip' /tmp/fx16-dom.html)"
echo "== num elements =="
grep -o '<span class="num[^>]*>[^<]*' /tmp/fx16-dom.html | head -8
echo "== body class =="
grep -o '<body[^>]*' /tmp/fx16-dom.html
echo "== console errors =="
grep -i 'console\|error' /tmp/fx16-err.log | head -6
echo FX16_DEBUG_DONE