#!/usr/bin/env bash
# §6 遗留修复验证：#14① pull per-node token + #14④ hub 多机历史落盘（node 维度）
# 用法：wsl -d Ubuntu -- bash <pulse-pro>/tools/s6-check.sh
set -u
cd "$(dirname "$0")/.."
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
go build -o /tmp/pulsed ./cmd/pulsed || { echo BUILD_FAIL; exit 1; }
pkill -x pulsed 2>/dev/null; sleep 1
rm -rf /tmp/pulse-s6-hub /tmp/pulse-s6-leaf
nohup /tmp/pulsed -addr 127.0.0.1:8425 -provider mock -token hubtok -data /tmp/pulse-s6-hub -node pulse-hub >/tmp/s6-hub.log 2>&1 &
nohup /tmp/pulsed -addr 127.0.0.1:8426 -provider mock -token leaftok -data /tmp/pulse-s6-leaf -node pulse-leaf -peer http://127.0.0.1:8425 -peer-token hubtok >/tmp/s6-leaf.log 2>&1 &
sleep 25
HUB=http://127.0.0.1:8425
echo "== 0) 落盘记录 node 分布（应含 pulse-hub 与 pulse-leaf）=="
ls -la /tmp/pulse-s6-hub/history/ 2>&1 | head -8
grep -ho '"node":"[^"]*"' /tmp/pulse-s6-hub/history/raw-*.jsonl 2>/dev/null | sort | uniq -c
echo "== 0b) node=* 计数 =="
curl -s "$HUB/api/v1/history-db?token=hubtok&key=cpu.total.util&node=*&step=1000" | python3 -c '
import json,sys
d=json.load(sys.stdin)
pts=d.get("points") or []
print(json.dumps({"source":d.get("source"),"n":len(pts)}))'
echo "== 0c) hub 日志尾 =="
tail -5 /tmp/s6-hub.log 2>/dev/null
echo "== 0d) leaf 日志尾 =="
tail -3 /tmp/s6-leaf.log 2>/dev/null
echo "== 1) push 样本落盘（node=pulse-leaf）：history-db?node=pulse-leaf&step=1000 =="
curl -s "$HUB/api/v1/history-db?token=hubtok&key=cpu.total.util&node=pulse-leaf&step=1000" | python3 -c '
import json,sys
d=json.load(sys.stdin)
pts=d.get("points") or []
print(json.dumps({"source":d.get("source"),"n":len(pts),"last":pts[-1]["ts"] if pts else None},ensure_ascii=False))'
echo "== 2) node=本机（hub 自己）：history-db?node=&step=1000 =="
curl -s "$HUB/api/v1/history-db?token=hubtok&key=cpu.total.util&node=&step=1000" | python3 -c '
import json,sys
d=json.load(sys.stdin)
pts=d.get("points") or []
print(json.dumps({"source":d.get("source"),"n":len(pts)},ensure_ascii=False))'
echo "== 4) pull per-node token：leaf token 与 hub 不同，添加后应取到指标 =="
curl -s -X POST "$HUB/api/v1/nodes?token=hubtok" -H 'Content-Type: application/json' \
  -d '{"url":"http://127.0.0.1:8426","nodeId":"s6-leaf","token":"leaftok"}' >/dev/null
sleep 12
curl -s "$HUB/api/v1/nodes?token=hubtok" | python3 -c '
import json,sys
d=json.load(sys.stdin)
for n in d["nodes"]:
    if n["nodeId"] in ("s6-leaf","pulse-leaf"):
        print(json.dumps({k:n.get(k) for k in ("nodeId","origin","url","token","cpuUtil","memUsedPercent","processCount")},ensure_ascii=False))'
echo "== 5) 错 token 对照：s6-bad 用错 token → 指标 null（如实）=="
curl -s -X POST "$HUB/api/v1/nodes?token=hubtok" -H 'Content-Type: application/json' \
  -d '{"url":"http://127.0.0.1:8426","nodeId":"s6-bad","token":"wrongtok"}' >/dev/null
sleep 8
curl -s "$HUB/api/v1/nodes?token=hubtok" | python3 -c '
import json,sys
d=json.load(sys.stdin)
for n in d["nodes"]:
    if n["nodeId"]=="s6-bad":
        print(json.dumps({k:n.get(k) for k in ("nodeId","origin","cpuUtil","processCount")},ensure_ascii=False))'
pkill -x pulsed 2>/dev/null
echo S6_CHECK_DONE
