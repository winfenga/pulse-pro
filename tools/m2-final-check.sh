#!/usr/bin/env bash
# M2 终验：压实（raw -> agg）+ WS alert 帧 + 落盘库统计
set -u
ROOT=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
cd "$ROOT" || exit 1
go vet ./... && go build -o /tmp/pulsed ./cmd/pulsed || exit 1
pkill -f 'addr 0.0.0.0:8422' 2>/dev/null
sleep 0.5
nohup /tmp/pulsed -addr 0.0.0.0:8422 -provider mock -token demo1234 -data /tmp/pulse-alerts \
  -alerts "$ROOT/tools/m2-alert-rules.json" -compact-every 1 >/tmp/pulse-8422.log 2>&1 &
sleep 20
echo "--- WS alert 帧（等 45s，覆盖 sustained 触发与状态翻转）"
node "$ROOT/tools/ws_alert_check.js" 8422 demo1234 45000
echo "--- 等压实（compact-every=1min，rawKeepAfter=10min）"
sleep 70
curl -s 'http://127.0.0.1:8422/api/v1/history-db?token=demo1234' | python3 -c '
import sys, json
print("stats:", json.dumps(json.load(sys.stdin)["stats"], ensure_ascii=False))
'
ls -la /tmp/pulse-alerts/history
echo "--- agg 查询（step=300000）"
NOW=$(python3 -c 'import time;print(int(time.time()*1000))')
curl -s "http://127.0.0.1:8422/api/v1/history-db?token=demo1234&key=cpu.total.util&from=$((NOW-3600000))&to=$NOW&step=300000" | head -c 500
echo
echo M2_FINAL_DONE