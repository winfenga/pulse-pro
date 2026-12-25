#!/usr/bin/env bash
# tools/m9-shot2.sh — M9 前端补拍：编辑器 Flame Bar 机位 + 下钻选中机位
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
S=/snap/bin/chromium
shot() {
  $S --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
    --window-size=1600,1000 --timeout=7000 --virtual-time-budget=9000 \
    --screenshot="$D/docs/$1" "$2" 2>&1 | tail -1
}
shot shot-m9-flame-editor.png 'http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&layout=layouts%2Fgame-layout.json&fx=cinematic&bartexture=flame&top=4038'
shot shot-m9-drill.png 'http://127.0.0.1:8420/?token=demo1234&theme=light&drill=3&top=5900'
ls -l "$D"/docs/shot-m9-flame-editor.png "$D"/docs/shot-m9-drill.png
echo SHOT2_DONE
