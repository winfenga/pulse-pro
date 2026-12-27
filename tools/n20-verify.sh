#!/usr/bin/env bash
# N20 验证：重建 + 重启 :8421 linux + ctxt 差分样本 + 5s CPU 实测
set -u
D=${PP_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}
cd "$D" || exit 1
export GOCACHE=${GOCACHE:-$HOME/.cache/go-build} GOPATH=${GOPATH:-$HOME/go}
echo "== fmt/vet/build =="
gofmt -l internal/provider/linux.go
go vet ./internal/provider/ && echo VET_OK
go build -o /tmp/pulsed-n20 ./cmd/pulsed && echo BUILD_OK
echo "== restart :8421 =="
kill 24859 2>/dev/null; sleep 1
nohup /tmp/pulsed-n20 -addr 0.0.0.0:8421 -provider linux -token wsltest -data /tmp/pulse-data2 >/tmp/n20.log 2>&1 &
sleep 4
echo "== sched_switch sample =="
curl -s 'http://127.0.0.1:8421/api/v1/metrics?token=wsltest&keys=ebpf.sched_switch.per_s' | python3 -c 'import sys,json;d=json.load(sys.stdin);s=d["samples"][0];print("source=",s["source"],"value=",round(s["value"],1),"unit=",s["unit"])'
echo "== 5s CPU =="
p=$(pgrep -f 'pulsed-n20' | head -1)
a=$(awk '{print $14+$15}' /proc/$p/stat); sleep 5; b=$(awk '{print $14+$15}' /proc/$p/stat)
echo "linux(:8421) CPU over 5s: $(( (b-a)*100/100/5 ))% of one core"
awk '{print "utime="$14" stime="$15}' /proc/$p/stat
echo "N20_VERIFY_DONE"