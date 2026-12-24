#!/usr/bin/env bash
# SRS 核对辅助：WSL 三实例 CPU%（5s 窗口）+ linux 样本键核对（坑 20：落盘脚本）
set -u
PIDS=$(pgrep -x pulsed | tr '\n' ',' | sed 's/,$//')
echo "pids=$PIDS"
top -b -n 2 -d 5 -p "$PIDS" 2>/dev/null | awk '/^ *PID/{h=1} h&&/pulsed/{print}' | tail -3
echo "--- linux :8421 sample core keys ---"
curl -s 'http://127.0.0.1:8421/api/v1/agent/snapshot?token=wsltest&compact=0' > /tmp/srs-snap.json
python3 - <<'PY'
import json
d = json.load(open('/tmp/srs-snap.json'))["data"]["metrics"]
ks = sorted(k for k in d if "core" in k)
print("sample-core-keys:", len(ks), ks[:2])
caps = json.load(open('/tmp/srs-caps.json'))["entries"] if False else None
PY
curl -s 'http://127.0.0.1:8421/api/v1/capabilities?token=wsltest' > /tmp/srs-caps.json
python3 - <<'PY'
import json
e = json.load(open('/tmp/srs-caps.json'))["entries"]
ks = [x["metricKey"] for x in e if x["metricKey"].startswith("cpu.core")]
print("caps-core-keys:", len(ks), ks[:2])
PY
echo SRS_CHECK_DONE