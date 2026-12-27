#!/usr/bin/env bash
# m14-shot.sh：编辑器 agent_audit_panel 存证（game-layout row6）
set -u
P="$(cd "$(dirname "$0")/.." && pwd)"
U='http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&layout=layouts%2Fgame-layout.json'
/snap/bin/chromium --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
  --window-size=1600,6400 --timeout=15000 --virtual-time-budget=15000 \
  --user-data-dir=/tmp/chr-m14 \
  --screenshot="$P/docs/shot-verify-m14-audit.png" "$U" 2>&1 | tail -1
ls -l --time-style=+%H:%M "$P"/docs/shot-verify-m14-audit.png