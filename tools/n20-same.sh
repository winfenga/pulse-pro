#!/usr/bin/env bash
# 同一时刻对照：旧 tracefs 扫描 vs 新 ctxt 差分（git stash 切代码）
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
cd "$D" || exit 1
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
git stash push -q internal/provider/linux.go && echo STASHED
go build -o /tmp/pulsed-old ./cmd/pulsed
git stash pop -q && echo POPPED
# 起旧实例 :8425（新实例 :8421 仍在跑）
nohup /tmp/pulsed-old -addr 0.0.0.0:8425 -provider linux -token oldtest -data /tmp/pulse-data3 >/tmp/n20-old.log 2>&1 &
oldpid=$!
sleep 8
echo "== same-instant compare =="
echo "old(tracefs) :8425 -> $(curl -s 'http://127.0.0.1:8425/api/v1/metrics?token=oldtest&keys=ebpf.sched_switch.per_s' | python3 -c 'import sys,json;s=json.load(sys.stdin)["samples"][0];print(s["source"],round(s["value"],1))')"
echo "new(ctxt)    :8421 -> $(curl -s 'http://127.0.0.1:8421/api/v1/metrics?token=wsltest&keys=ebpf.sched_switch.per_s' | python3 -c 'import sys,json;s=json.load(sys.stdin)["samples"][0];print(s["source"],round(s["value"],1))')"
echo "vmstat cs    -> $(vmstat 1 2 | tail -1 | awk '{print $12}')"
kill $oldpid 2>/dev/null
echo "N20_SAME_DONE"