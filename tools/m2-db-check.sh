#!/usr/bin/env bash
# M2 落盘库与告警帧验证：raw 查询 / 压实 / WS alert 帧
set -u
ROOT=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
cd "$ROOT" || exit 1
go build -o /tmp/pulsed ./cmd/pulsed || exit 1
pkill -f 'addr 0.0.0.0:8422' 2>/dev/null
sleep 0.5
# 压实周期设 1 分钟，便于当场看到 agg 分片
nohup /tmp/pulsed -addr 0.0.0.0:8422 -provider mock -token demo1234 -data /tmp/pulse-alerts \
  -alerts "$ROOT/tools/m2-alert-rules.json" -compact-every 1 >/tmp/pulse-8422.log 2>&1 &
sleep 10
B=http://127.0.0.1:8422
T=demo1234
echo "--- history-db（ring 外区间 -> 落盘库）"
NOW=$(date +%s%3N)
FROM=$((NOW - 7200000))
curl -s "$B/api/v1/history-db?token=$T&key=cpu.total.util&from=$FROM&to=$NOW&step=60000" | python3 -c '
import sys, json
d = json.load(sys.stdin)
print("source:", d["source"], "points:", len(d["points"]), "warnings:", d["warnings"])
print("stats:", json.dumps(d["stats"], ensure_ascii=False))
for p in d["points"][:3]:
    print("  ", p)
'
echo "--- WS alert 帧（10s 内应收到 type=alert）"
node "$ROOT/tools/ws_alert_check.js" 8422 $T 14000
echo "--- 等待压实（compact-every=1min）"
sleep 55
curl -s "$B/api/v1/history-db?token=$T" | python3 -c '
import sys, json
d = json.load(sys.stdin)
print("stats:", json.dumps(d["stats"], ensure_ascii=False))
'
ls -la /tmp/pulse-alerts/history | head -8
echo M2_DB_DONE
