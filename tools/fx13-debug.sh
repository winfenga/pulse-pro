#!/bin/bash
# FX-13 调试：dump 编辑器 DOM，看拓扑组件渲染到哪一步
set -u
U='http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&layout=layouts%2Fgame-layout.json&fx=cinematic'
/snap/bin/chromium --headless=new --no-sandbox --disable-gpu --virtual-time-budget=14000 --dump-dom "$U" 2>/dev/null > /tmp/ed-dom.html
echo "== ed-comp count: $(grep -c 'class="ed-comp' /tmp/ed-dom.html)"
echo "== markers =="
grep -o 'ed-topo\|topo-node\|topo-dot\|topo-center\|animateMotion' /tmp/ed-dom.html | sort | uniq -c
echo "== ed-status =="
grep -o 'id="ed-status">[^<]*' /tmp/ed-dom.html
echo "== component types in DOM =="
grep -o 'ed-type">[a-z_]*' /tmp/ed-dom.html | sort | uniq -c
echo "== canvas count: $(grep -c '<canvas' /tmp/ed-dom.html)"
echo "== layout fetch check =="
curl -s 'http://127.0.0.1:8420/api/v1/layouts?token=demo1234&name=layouts%2Fgame-layout.json' | head -c 120
echo
echo FX13_DEBUG_DONE