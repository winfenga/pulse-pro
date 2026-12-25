#!/usr/bin/env bash
# 对照：/proc/stat ctxt 手动差分 vs 旧 tracefs 扫描（同一时刻）
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
cd "$D" || exit 1
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
# 手动 ctxt 差分（5s）
c1=$(awk '/^ctxt /{print $2}' /proc/stat)
t1=$(python3 -c 'import time;print(time.time())')
sleep 5
c2=$(awk '/^ctxt /{print $2}' /proc/stat)
t2=$(python3 -c 'import time;print(time.time())')
python3 -c "print('manual ctxt rate: %.1f/s' % (($c2-$c1)/($t2-$t1)))"
# 旧二进制 tracefs 实例 :8425
go build -o /tmp/pulsed-old ./cmd/pulsed 2>/dev/null
nohup /tmp/pulsed-old -addr 0.0.0.0:8425 -provider linux -token oldtest -data /tmp/pulse-data3 >/tmp/n20-old.log 2>&1 &
sleep 6
echo "old(tracefs) :8425 ->"
curl -s 'http://127.0.0.1:8425/api/v1/metrics?token=oldtest&keys=ebpf.sched_switch.per_s' | python3 -c 'import sys,json;d=json.load(sys.stdin);s=d["samples"][0];print("source=",s["source"],"value=",round(s["value"],1))'
echo "new(ctxt)    :8421 ->"
curl -s 'http://127.0.0.1:8421/api/v1/metrics?token=wsltest&keys=ebpf.sched_switch.per_s' | python3 -c 'import sys,json;d=json.load(sys.stdin);s=d["samples"][0];print("source=",s["source"],"value=",round(s["value"],1))'
kill %1 2>/dev/null
echo "N20_COMPARE_DONE"