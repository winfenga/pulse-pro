#!/usr/bin/env bash
# tools/m6-final.sh — M6 收尾一键：build + 录制实例/回放实例/普通实例 + sessions/ebpf/replay 断言 + 截图
set -u
ROOT=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
D=$ROOT/docs
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
cd "$ROOT" || exit 1

echo "== gofmt / vet / test / build =="
gofmt -l .
go vet ./... 2>&1
go test ./internal/model/ 2>&1 | tail -1
go build -o /tmp/pulsed ./cmd/pulsed || exit 1
echo BUILD_OK

pkill -x pulsed 2>/dev/null; sleep 0.5
rm -rf /tmp/pulse-m6 /tmp/pulse-m6b
nohup /tmp/pulsed -addr 0.0.0.0:8430 -provider mock -token m6tok -node m6-rec -data /tmp/pulse-m6 >/tmp/p-m6-8430.log 2>&1 &
sleep 8
SID=$(curl -s "http://127.0.0.1:8430/api/v1/sessions?token=m6tok" | python3 -c 'import sys,json;print(json.load(sys.stdin)["current"])')
nohup /tmp/pulsed -addr 0.0.0.0:8431 -provider replay -token m6rp -node m6-replay -data /tmp/pulse-m6b \
  -session "/tmp/pulse-m6/sessions/$SID.ndjson" >/tmp/p-m6-8431.log 2>&1 &
nohup /tmp/pulsed -addr 0.0.0.0:8420 -provider mock -token demo1234 -data /tmp/pulse-data >/tmp/pulse-8420.log 2>&1 &
nohup /tmp/pulsed -addr 0.0.0.0:8421 -provider linux -token wsltest -data /tmp/pulse-data2 >/tmp/pulse-8421.log 2>&1 &
sleep 8
for p in 8430 8431 8420 8421; do printf "%s " $p; curl -s -m 3 "http://127.0.0.1:$p/healthz"; echo; done

echo "== sessions / replay 断言 =="
curl -s "http://127.0.0.1:8430/api/v1/sessions?token=m6tok" | python3 -c '
import sys,json;d=json.load(sys.stdin)
s=d["sessions"][0]; print("sessions:",len(d["sessions"]),"current samples:",s["samples"],"procs:",s["procs"])'
curl -s -o /dev/null -w 'replay data %{http_code}\n' "http://127.0.0.1:8430/api/v1/sessions/replay?token=m6tok&id=$SID"
curl -s "http://127.0.0.1:8431/api/v1/metrics?token=m6rp&keys=cpu.total.util" | python3 -c '
import sys,json;s=json.load(sys.stdin)["samples"];print("replay instance samples:",len(s))'
curl -s "http://127.0.0.1:8421/api/v1/capabilities?token=wsltest" | python3 -c '
import sys,json;print("ebpf caps:",[ (e["metricKey"],e["support"]) for e in json.load(sys.stdin)["entries"] if e["metricKey"].startswith("ebpf")])'

echo "== 截图 =="
shot() {
  /snap/bin/chromium --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
    --window-size="$3" --timeout=9000 --virtual-time-budget="${4:-12000}" \
    --screenshot="$D/$1" "$2" 2>&1 | tail -1
}
shot shot-verify-m6-sessions-light.png "http://127.0.0.1:8430/?token=m6tok&theme=light&fx=cinematic" 1600,4400 25000
shot shot-verify-m6-fx-subtle-light.png "http://127.0.0.1:8420/?token=demo1234&theme=light&fx=subtle" 1600,1000 25000
shot shot-verify-m6-fx-cinematic-dark.png "http://127.0.0.1:8420/?token=demo1234&theme=dark&fx=cinematic" 1600,1000 25000
shot shot-verify-m6-replay-light.png "http://127.0.0.1:8431/?token=m6rp&theme=light" 1600,1400
ls -l "$D"/shot-verify-m6-*.png
echo M6_FINAL_DONE
