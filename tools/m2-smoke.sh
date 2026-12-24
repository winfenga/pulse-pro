#!/usr/bin/env bash
# M2 冒烟：mock 实例上新端点（alerts / process-history / history-db / capabilities 新键）
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
pkill -x pulsed-m2 2>/dev/null
sleep 0.3
nohup /tmp/pulsed-m2 -addr 127.0.0.1:8430 -provider mock -token m2test -data /tmp/pulse-m2 >/tmp/pulse-m2.log 2>&1 &
sleep 7
T=m2test
B=http://127.0.0.1:8430
echo "--- log"; tail -6 /tmp/pulse-m2.log
echo "--- alerts"; curl -s "$B/api/v1/alerts?token=$T" | head -c 900; echo
echo "--- proc-history"; curl -s "$B/api/v1/process-history?token=$T&key=process.cpu.util&limit=3&step=1000" | head -c 700; echo
echo "--- history-db stats"; curl -s "$B/api/v1/history-db?token=$T" | head -c 500; echo
echo "--- history ring+db"; curl -s "$B/api/v1/history?token=$T&keys=cpu.total.util&step=5000" | head -c 300; echo
echo "--- caps new keys"
curl -s "$B/api/v1/capabilities?token=$T" > /tmp/m2-caps.json
python3 - "$D" <<'PY'
import json,sys
d=json.load(open('/tmp/m2-caps.json'))
pref=("gpu","process","power.gpu","battery","disk")
for e in d["entries"]:
    if e["metricKey"].startswith(pref):
        print(f'{e["metricKey"]:38s} {e["support"]:10s} {e["source"]:12s} {e.get("note","")[:60]}')
PY
echo "--- agent snapshot alerts/history"
curl -s "$B/api/v1/agent/snapshot?token=$T&compact=1" | python3 -c 'import sys,json;d=json.load(sys.stdin)["data"];print("alerts:",json.dumps(d["alerts"])[:400]);print("history:",json.dumps(d["history"])[:300]);print("links:",list(d["links"]))'
echo "--- history dir"
ls -la /tmp/pulse-m2/history 2>/dev/null | head -8
echo "M2_SMOKE_DONE"