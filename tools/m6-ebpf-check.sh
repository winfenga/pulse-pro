#!/usr/bin/env bash
# M6 eBPF 探测验证：ebpf.* 能力键 + ebpf.sched_switch.per_s 样本
set -u
ROOT=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
cd "$ROOT" || exit 1
go build -o /tmp/pulsed ./cmd/pulsed || exit 1
pkill -x pulsed 2>/dev/null; sleep 0.5
rm -rf /tmp/pulse-e
nohup /tmp/pulsed -addr 0.0.0.0:8432 -provider linux -token e1 -node m6-ebpf -data /tmp/pulse-e >/tmp/p-e.log 2>&1 &
sleep 7
curl -s 'http://127.0.0.1:8432/api/v1/capabilities?token=e1' | python3 -c '
import sys,json
for e in json.load(sys.stdin)["entries"]:
    if e["metricKey"].startswith("ebpf"):
        print(e["metricKey"], e["support"], e["source"], e["note"][:70])'
curl -s 'http://127.0.0.1:8432/api/v1/metrics?token=e1&keys=ebpf.sched_switch.per_s' | python3 -c '
import sys,json
s = json.load(sys.stdin)["samples"]
print("sample:", [(round(x["value"],1) if x["value"] is not None else None, x["source"]) for x in s])'
echo M6_EBPF_DONE