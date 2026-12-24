#!/usr/bin/env bash
# M2 冒烟（linux provider）：进程 CPU% 瞬态修复、GPU/电池/NVMe 能力、归因样本
set -u
pkill -x pulsed-m2-linux 2>/dev/null
sleep 0.3
nohup /tmp/pulsed-m2 -addr 127.0.0.1:8431 -provider linux -token m2linux -data /tmp/pulse-m2l >/tmp/pulse-m2l.log 2>&1 &
sleep 9
T=m2linux
B=http://127.0.0.1:8431
echo "--- top procs (cpu%)"
curl -s "$B/api/v1/processes?token=$T" | python3 -c 'import sys,json;d=json.load(sys.stdin);[print(f"{p[\"pid\"]:>6} {p[\"name\"][:16]:16s} cpu={p[\"cpuPercent\"]:6.1f} rss={p[\"memRssBytes\"]/2**20:8.1f}MB pss={p.get(\"memPssBytes\",0)/2**20:8.1f}MB thr={p.get(\"threads\",0)}") for p in d["processes"][:6]]'
echo "--- proc-history (linux)"
curl -s "$B/api/v1/process-history?token=$T&key=process.cpu.util&limit=3&step=1000" | python3 -c 'import sys,json;d=json.load(sys.stdin);print("keys:",d["availableKeys"]);[print(f"pid={s[\"pid\"]} {s[\"name\"]} latest={s[\"latest\"]:.1f} pts={len(s[\"points\"])}") for s in d["series"]]'
echo "--- gpu/battery/nvme caps"
curl -s "$B/api/v1/capabilities?token=$T" > /tmp/m2l-caps.json
python3 - <<'PY'
import json
d=json.load(open('/tmp/m2l-caps.json'))
for e in d["entries"]:
    if e["metricKey"].startswith(("gpu","power.gpu","battery","disk.nvme","process","power.process")):
        print(f'{e["metricKey"]:36s} {e["support"]:10s} {e["source"]:12s} {e.get("note","")[:64]}')
PY
echo "--- alerts"
curl -s "$B/api/v1/alerts?token=$T" | python3 -c 'import sys,json;d=json.load(sys.stdin);print("active:",len(d["active"]),"recent:",len(d["recent"]));[print(" ",a["level"],a["metricKey"],a["message"][:110]) for a in (d["active"]+d["recent"])[:5]]'
echo "M2_LINUX_DONE"