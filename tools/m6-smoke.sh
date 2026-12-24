#!/usr/bin/env bash
# tools/m6-smoke.sh — M6 冒烟：会话录制/列表/新开/删除/回放数据 + ReplayProvider + 落盘库索引
set -u
ROOT=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
cd "$ROOT" || exit 1
go build -o /tmp/pulsed ./cmd/pulsed || exit 1
pkill -x pulsed 2>/dev/null; sleep 0.5
rm -rf /tmp/pulse-m6
nohup /tmp/pulsed -addr 0.0.0.0:8430 -provider mock -token m6tok -node m6-rec -data /tmp/pulse-m6 >/tmp/p-m6-8430.log 2>&1 &
sleep 8
H=http://127.0.0.1:8430
echo "== sessions list（应含当前录制会话，samples>0） =="
curl -s "$H/api/v1/sessions?token=m6tok" | python3 -c '
import sys,json;d=json.load(sys.stdin)
print("current:",d.get("current"),"enabled:",d.get("enabled"))
for s in d.get("sessions",[]): print(" ",s["sid"],"samples=",s["samples"],"procs=",s["procs"],"bytes=",s["bytes"],"active=",s["active"])'
SID=$(curl -s "$H/api/v1/sessions?token=m6tok" | python3 -c 'import sys,json;print(json.load(sys.stdin)["current"])')
echo "== replay data（sid=$SID） =="
curl -s "$H/api/v1/sessions/replay?token=m6tok&id=$SID" | python3 -c '
import sys,json;d=json.load(sys.stdin)
print("meta:",d["meta"]); print("samples:",len(d["samples"]),"procs:",len(d["procs"]),"alerts:",len(d["alerts"]))
attrib=[s for s in d["samples"] if s.get("attribution")]; print("attributed:",len(attrib))'
echo "== POST 新开 + DELETE =="
NEW=$(curl -s -X POST "$H/api/v1/sessions?token=m6tok" -d '{}' | python3 -c 'import sys,json;print(json.load(sys.stdin)["current"])')
echo "new sid=$NEW"
curl -s -X DELETE "$H/api/v1/sessions?token=m6tok&id=$NEW" | head -c 120; echo
echo "== 落盘库索引（查询宽区间触发建索引 → ls idx-*.json） =="
NOW=$(python3 -c 'import time;print(int(time.time()*1000))')
curl -s "$H/api/v1/history?token=m6tok&keys=cpu.total.util&from=$((NOW-7200000))&to=$NOW&step=60000" | python3 -c 'import sys,json;d=json.load(sys.stdin);print("source:",d["source"],"pts:",len(d["series"].get("cpu.total.util",[])))'
ls /tmp/pulse-m6/history/ | head -8
echo "== ReplayProvider（-provider replay -session 最新文件） =="
SESS=$(ls -t /tmp/pulse-m6/history/../../sessions/*.ndjson 2>/dev/null | head -1)
SESS=$(ls -t /tmp/pulse-m6/sessions/*.ndjson | head -1)
nohup /tmp/pulsed -addr 0.0.0.0:8431 -provider replay -token m6rp -node m6-replay -data /tmp/pulse-m6b -session "$SESS" >/tmp/p-m6-8431.log 2>&1 &
sleep 6
curl -s "http://127.0.0.1:8431/api/v1/capabilities?token=m6rp" | python3 -c '
import sys,json;d=json.load(sys.stdin)
print("platform:",d["platform"],"entries:",len(d["entries"]))
sup=[e for e in d["entries"] if e["support"]=="supported"]; print("supported:",len(sup),"source:",sup[0]["source"] if sup else "-")'
curl -s "http://127.0.0.1:8431/api/v1/metrics?token=m6rp&keys=cpu.total.util" | python3 -c '
import sys,json;d=json.load(sys.stdin)
print("replay samples:",len(d["samples"]), [round(s["value"],1) for s in d["samples"][:3] if s["value"] is not None])'
curl -s "http://127.0.0.1:8431/api/v1/processes?token=m6rp" | python3 -c 'import sys,json;print("replay procs:",len(json.load(sys.stdin)["processes"]))'
echo M6_SMOKE_DONE