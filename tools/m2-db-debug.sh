#!/usr/bin/env bash
set -u
B=http://127.0.0.1:8422
# 注意：本机 date +%s%3N 给出的是纳秒（坑：不用它算毫秒），毫秒一律走 python3
NOW=$(python3 -c 'import time;print(int(time.time()*1000))')
FROM=$((NOW - 7200000))
echo "now=$NOW from=$FROM  local=$(date)"
curl -s "$B/api/v1/history-db?token=demo1234&key=cpu.total.util&from=$FROM&to=$NOW&step=60000" | head -c 800
echo
echo "--- 同一区间走 /api/v1/history（应回落落盘库）"
curl -s "$B/api/v1/history?token=demo1234&keys=cpu.total.util&from=$FROM&to=$NOW&step=60000" | head -c 400
echo
