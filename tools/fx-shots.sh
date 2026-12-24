#!/bin/bash
# tools/fx-shots.sh — FX-11/13/15/16/17 存证（M6 遗留 §6.15①）。
# 截图 + headless DOM 断言（涟漪/翻页为瞬态，重试至捕获；平移需空闲 >5min 虚拟时间）。
# 前置：mock :8420 已起。用法：bash tools/fx-shots.sh
set -u
ROOT=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
D=$ROOT/docs
CHROME=/snap/bin/chromium
shot() { # shot <out.png> <url> <budget_ms> [w] [h]
  $CHROME --headless=new --no-sandbox --disable-gpu --hide-scrollbars \
    --window-size=${4:-1600},${5:-1000} --timeout=$(( ${6:-9000} )) --virtual-time-budget=$3 \
    --screenshot="$D/$1" "$2" 2>&1 | tail -1
}
dom() { # dom <url> <budget_ms> → stdout
  $CHROME --headless=new --no-sandbox --disable-gpu --virtual-time-budget=$2 \
    --dump-dom "$1" 2>/dev/null
}
retry_grep() { # retry_grep <pattern> <url> <budget> <tries> <label>
  local pat=$1 url=$2 bud=$3 n=${4:-6}
  for i in $(seq 1 $n); do
    if dom "$url" $bud | grep -q "$pat"; then echo "$5 OK (try $i)"; return 0; fi
  done
  echo "$5 FAIL"; return 1
}
B=9000
# FX-11 涟漪（cinematic；瞬态 350ms/帧 → 重试捕获 DOM）
RIP_URL='http://127.0.0.1:8420/?token=demo1234&fx=cinematic&theme=light&fxdemo=1'
retry_grep 'fx-ripple' "$RIP_URL" 12000 4 FX11
shot shot-verify-fx11-ripple-light.png "$RIP_URL" $B
# FX-16 大屏翻页（?bigscreen=1 → KPI 48px + 翻页类）
FLIP_URL='http://127.0.0.1:8420/?token=demo1234&bigscreen=1&fx=cinematic&theme=light&fxdemo=1'
retry_grep 'fx-flip' "$FLIP_URL" 12000 4 FX16
shot shot-verify-fx16-bigscreen-light.png "$FLIP_URL" $B
# FX-17 屏保平移（空闲 5min → 虚拟时间 320s；.shell 出现 translate3d）
retry_grep 'translate3d' 'http://127.0.0.1:8420/?token=demo1234&bigscreen=1&fx=cinematic&theme=dark' 320000 1 FX17
shot shot-verify-fx17-pan-dark.png 'http://127.0.0.1:8420/?token=demo1234&bigscreen=1&fx=cinematic&theme=dark' 320000
# FX-13 拓扑流光（编辑器 bigscreen 布局含 b-topo 拓扑组件：topo-dot + animateMotion）
TOPO_URL='http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&layout=layouts%2Fbigscreen-layout.json&fx=cinematic'
retry_grep 'topo-dot' "$TOPO_URL" 14000 4 FX13
retry_grep 'animateMotion' "$TOPO_URL" 14000 2 FX13-motion
shot shot-verify-fx13-topo-light.png "$TOPO_URL" $B
# FX-15 热力过渡（同机位；色块静态可见，过渡靠 rAF——DOM 无法断言，截图存证）
shot shot-verify-fx15-heat-light.png 'http://127.0.0.1:8420/?token=demo1234&edit=1&theme=light&layout=layouts%2Fgame-layout.json&fx=cinematic' $B
ls -l "$D"/shot-verify-fx*.png
echo FX_SHOTS_DONE
