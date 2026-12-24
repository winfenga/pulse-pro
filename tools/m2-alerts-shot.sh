#!/usr/bin/env bash
# :8422 演示告警实例（低阈值规则）重启 + 告警条截图存证
set -u
ROOT=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
pkill -f 'addr 0.0.0.0:8422' 2>/dev/null
sleep 0.5
nohup /tmp/pulsed -addr 0.0.0.0:8422 -provider mock -token demo1234 -data /tmp/pulse-alerts \
  -alerts "$ROOT/tools/m2-alert-rules.json" >/tmp/pulse-8422.log 2>&1 &
sleep 14
curl -s 'http://127.0.0.1:8422/api/v1/alerts?token=demo1234' | python3 -c '
import sys, json
d = json.load(sys.stdin)
print("active:", len(d["active"]))
for a in d["active"]:
    print(" ", a["level"], a["metricKey"], round(a["value"], 1), a["message"][:80])
'
/snap/bin/chromium --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
  --window-size=1600,1000 --timeout=12000 --virtual-time-budget=12000 \
  --screenshot="$ROOT/docs/shot-verify-m2-alerts-light.png" \
  'http://127.0.0.1:8422/?token=demo1234&theme=light' 2>&1 | tail -1
echo ALERTS_SHOT_DONE