#!/usr/bin/env bash
# tools/m9-fe.sh — M9 前端验收：重编 + 重启双实例 + 新页面/Flame Bar/对比/下钻/侧滑截图
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
cd "$D" || exit 1
export GOCACHE=/root/.cache/go-build
export GOPATH=/root/go

echo "== build =="
go build -o /tmp/pulsed-m9 ./cmd/pulsed && go build -o /tmp/pulsed-n20 ./cmd/pulsed && echo BUILD_OK

echo "== restart =="
pkill -x pulsed-m9 2>/dev/null
pkill -x pulsed-n20 2>/dev/null
sleep 0.6
nohup /tmp/pulsed-m9 -addr 0.0.0.0:8420 -provider mock -token demo1234 -data /tmp/pulse-data >/tmp/m9.log 2>&1 &
nohup /tmp/pulsed-n20 -addr 0.0.0.0:8421 -provider linux -token wsltest -data /tmp/pulse-data2 >/tmp/n20.log 2>&1 &
sleep 2.5
curl -s -o /dev/null -w '8420 index %{http_code}\n' 'http://127.0.0.1:8420/?token=demo1234'
curl -s -o /dev/null -w '8421 index %{http_code}\n' 'http://127.0.0.1:8421/?token=wsltest'
curl -s 'http://127.0.0.1:8420/app.js' | grep -c 'node-cards\|drillSelect' || true

S=/snap/bin/chromium
shot() { # shot <out.png> <url>
  $S --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
    --window-size=1600,1000 --timeout=7000 --virtual-time-budget=9000 \
    --screenshot="$D/docs/$1" "$2" 2>&1 | tail -1
}
shotT() { # 加高窗口：纳入首屏以下区块
  $S --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
    --window-size=1600,1700 --timeout=9000 --virtual-time-budget=11000 \
    --screenshot="$D/docs/$1" "$2" 2>&1 | tail -1
}
shotT shot-m9-overview-light.png 'http://127.0.0.1:8420/?token=demo1234&theme=light'
shotT shot-m9-detail.png 'http://127.0.0.1:8420/?token=demo1234&theme=light&top=4472'
shotT shot-m9-drill.png 'http://127.0.0.1:8420/?token=demo1234&theme=light&drill=3&top=6148'
shotT shot-m9-nodes.png 'http://127.0.0.1:8420/?token=demo1234&theme=light&drawer=hq&top=3125'
shot shot-m9-flame-editor.png 'http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&layout=layouts%2Fgame-layout.json&fx=cinematic&bartexture=flame'
shot shot-m9-contrast.png 'http://127.0.0.1:8420/?token=demo1234&theme=dark&contrast=1'
ls -l "$D"/docs/shot-m9-*.png
echo M9FE_DONE
