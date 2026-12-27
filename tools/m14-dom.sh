#!/usr/bin/env bash
# m14-dom.sh：dump-dom 核实编辑器审计面板渲染
set -u
U='http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&layout=layouts%2Fgame-layout.json'
/snap/bin/chromium --headless=new --no-sandbox --disable-gpu --virtual-time-budget=15000 \
  --user-data-dir=/tmp/chr-m14b --dump-dom "$U" 2>/dev/null > /tmp/m14-dom.html
wc -c /tmp/m14-dom.html
echo "--- 审计日志 count:"; grep -c "审计日志" /tmp/m14-dom.html
echo "--- agent_audit_panel:"; grep -o "agent_audit_panel" /tmp/m14-dom.html | head -3
echo "--- ed-cbody classes:"; grep -o 'class="ed-cbody[^"]*"' /tmp/m14-dom.html | sort | uniq -c
echo "--- audit entries span sample:"; grep -o 'agent_snapshot[^<]*' /tmp/m14-dom.html | head -2
echo DONE