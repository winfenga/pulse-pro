#!/usr/bin/env bash
# tools/m9-probe.sh — 重编重启 + probe 分区偏移（截图定位用）
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
cd "$D" || exit 1
export GOCACHE=/root/.cache/go-build
export GOPATH=/root/go
go build -o /tmp/pulsed-m9 ./cmd/pulsed && go build -o /tmp/pulsed-n20 ./cmd/pulsed && echo BUILD_OK
pkill -x pulsed-m9 2>/dev/null
pkill -x pulsed-n20 2>/dev/null
sleep 0.6
nohup /tmp/pulsed-m9 -addr 0.0.0.0:8420 -provider mock -token demo1234 -data /tmp/pulse-data >/tmp/m9.log 2>&1 &
nohup /tmp/pulsed-n20 -addr 0.0.0.0:8421 -provider linux -token wsltest -data /tmp/pulse-data2 >/tmp/n20.log 2>&1 &
sleep 2.5
/snap/bin/chromium --headless=new --no-sandbox --disable-gpu --virtual-time-budget=9000 \
  --dump-dom 'http://127.0.0.1:8420/?token=demo1234&probe=1&edit=1&layout=layouts%2Fgame-layout.json' 2>/dev/null > /tmp/probe-dom.html
grep -o 'id="probe-out">[^<]*' /tmp/probe-dom.html
echo PROBE_DONE
