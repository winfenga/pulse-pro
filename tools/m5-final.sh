#!/usr/bin/env bash
# tools/m5-final.sh — M5 收尾一键：gofmt/vet/build + 5 实例 + 新端点复验 + 截图存证
# 实例：mock :8420 / linux :8421 / mock+告警 :8422 / hub :8423 / leaf :8424（push → hub）
set -u
ROOT=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
D=$ROOT/docs
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
cd "$ROOT" || exit 1

echo "== gofmt =="; gofmt -l .
echo "== vet =="; go vet ./... 2>&1
go build -o /tmp/pulsed ./cmd/pulsed || exit 1
echo BUILD_OK

pkill -x pulsed 2>/dev/null; sleep 0.5
nohup /tmp/pulsed -addr 0.0.0.0:8420 -provider mock -token demo1234 -data /tmp/pulse-data >/tmp/pulse-8420.log 2>&1 &
nohup /tmp/pulsed -addr 0.0.0.0:8421 -provider linux -token wsltest -data /tmp/pulse-data2 >/tmp/pulse-8421.log 2>&1 &
nohup /tmp/pulsed -addr 0.0.0.0:8422 -provider mock -token demo1234 -data /tmp/pulse-alerts \
  -alerts "$ROOT/tools/m2-alert-rules.json" >/tmp/pulse-8422.log 2>&1 &
nohup /tmp/pulsed -addr 0.0.0.0:8423 -provider mock -token hubtok -node pulse-hub -data /tmp/pulse-hub >/tmp/p-8423.log 2>&1 &
nohup /tmp/pulsed -addr 0.0.0.0:8424 -provider linux -token leaf1 -node pulse-leaf -data /tmp/pulse-leaf \
  -peer http://127.0.0.1:8423 -peer-token hubtok >/tmp/p-8424.log 2>&1 &
sleep 20
for p in 8420 8421 8422 8423 8424; do printf "%s " $p; curl -s -m 3 "http://127.0.0.1:$p/healthz"; echo; done

echo "== REST :8420（M2/M5 新端点） =="
for u in \
  "api/v1/process-history?token=demo1234&key=process.cpu.util&limit=3" \
  "api/v1/history?token=demo1234&keys=cpu.total.util&step=5000" \
  "api/v1/nodes?token=demo1234" \
  "api/v1/auth?token=demo1234" ; do
  code=$(curl -s -o /tmp/rv.out -w '%{http_code}' -m 5 "http://127.0.0.1:8420/$u")
  echo "$code  /$u  bytes=$(wc -c </tmp/rv.out)"
done
echo "== ingest POST roundtrip (:8420) =="
curl -s -X POST "http://127.0.0.1:8420/api/v1/ingest?token=demo1234" -H 'Content-Type: application/json' \
  -d '{"nodeId":"rv-node","platform":"linux","samples":[{"ts":1,"metricKey":"cpu.total.util","value":1.0,"unit":"%","quality":"available","source":"proc"}]}' | head -c 160; echo

echo "== hub :8423 nodes（期望 self + push=leaf + mdns 互见） =="
curl -s "http://127.0.0.1:8423/api/v1/nodes?token=hubtok" | python3 "$ROOT/tools/m5-nodes.py" nodes
SH=$(curl -s -X POST "http://127.0.0.1:8423/api/v1/auth?token=hubtok" -d '{"ttlS":3600}' \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')
echo "share=$SH"
curl -s -o /dev/null -w 'share token metrics: %{http_code}\n' "http://127.0.0.1:8423/api/v1/metrics?token=$SH"

echo "== 截图 =="
shot() { # shot <out.png> <url> <WxH>
  /snap/bin/chromium --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
    --window-size="$3" --timeout=9000 --virtual-time-budget=12000 \
    --screenshot="$D/$1" "$2" 2>&1 | tail -1
}
shot shot-verify-m5-hub-light.png       "http://127.0.0.1:8423/?token=hubtok&theme=light" 1600,3600
shot shot-verify-m5-hub-dark.png        "http://127.0.0.1:8423/?token=hubtok&theme=dark"  1600,3600
shot shot-verify-m5-share-light.png     "http://127.0.0.1:8423/?token=$SH&theme=light"    1600,1000
shot shot-verify-m5-editor-stacked.png  "http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light" 1600,2200
ls -l "$D"/shot-verify-m5-*.png
echo M5_FINAL_DONE
