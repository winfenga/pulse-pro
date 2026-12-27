#!/usr/bin/env bash
# m12-cast-live.sh — M12 前端验收：活 cast（tqdm 式进度行，K.5 verified 解析）+ 编辑器截图。
# 用法：bash tools/m12-cast-live.sh [port] [token]
set -u
P=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
PORT=${1:-8420}
TOK=${2:-demo1234}
nohup /tmp/pulsecast run --url "http://127.0.0.1:${PORT}" --token "$TOK" --tag fe-live -- \
  bash -c 'for i in $(seq 1 20); do p=$((i*5)); f=$((i/2)); bar=$(printf "%*s" "$f" "" | tr " " "#"); echo "${p}%|${bar} | ${i}/20"; sleep 0.5; done' \
  > /root/cast-fe2.log 2>&1 &
sleep 1
rm -rf /tmp/chr-fresh
/snap/bin/chromium --headless --disable-gpu --no-sandbox --user-data-dir=/tmp/chr-fresh \
  --window-size=1600,6400 --virtual-time-budget=15000 \
  --screenshot="$P/docs/shot-verify-m12-cast-light.png" \
  "http://localhost:${PORT}/?token=${TOK}&edit=1&layout=layouts%2Fgame-layout.json&theme=light" 2>&1 | tail -1
echo M12_CAST_SHOT_DONE