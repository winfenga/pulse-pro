#!/bin/bash
# 编辑器拖拽验收（§6.12 / FX-05）：edtest=1 合成 PointerEvent 走一遍 + dump 取结果
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
U='http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&fx=cinematic&layout=layouts%2Fgame-layout.json&edtest=1'
/snap/bin/chromium --headless=new --no-sandbox --disable-gpu --virtual-time-budget=9000 \
  --dump-dom "$U" 2>/dev/null > /tmp/edtest-dom.html
echo "== ed-test-result =="
grep -o 'id="ed-test-result">[^<]*' /tmp/edtest-dom.html
echo "== server side =="
curl -s "$D/../pulse-pro/api/v1/layouts?token=demo1234&name=game-layout.json" 2>/dev/null | head -c 80
curl -s 'http://127.0.0.1:8420/api/v1/layouts?token=demo1234&name=game-layout.json' \
  | python3 -c 'import sys,json;d=json.load(sys.stdin);print("server version:",d.get("version"));print("first comp pos:",d["components"][0]["position"])'
echo EDTEST_DONE