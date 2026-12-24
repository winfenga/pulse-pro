#!/usr/bin/env bash
# 会话保留期验证（§6.15③）：
# 1) 在 /tmp/pulse-data/sessions 种两个旧会话（10 天前 / 4 天前）
# 2) 重启 :8420（默认 -session-keep-days=7）
# 3) 断言：10 天前的被清、4 天前的保留、GET /api/v1/sessions 回报 retention
# 用法：wsl -d Ubuntu -- bash <工程路径>/tools/m6-keep-check.sh
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
S=/tmp/pulse-data/sessions
mkdir -p "$S"
printf '{"meta":1,"sid":"20261214-101010","node":"old","platform":"linux","start":1797000000000,"intervalMs":1000}\n' > "$S/20261214-101010.ndjson"
printf '{"meta":1,"sid":"20261220-090000","node":"old2","platform":"linux","start":1797600000000,"intervalMs":1000}\n' > "$S/20261220-090000.ndjson"
echo "== seeded =="; ls "$S"
bash "$D/tools/restart-m2.sh" | tail -4
echo "== after restart (keep-days=7 default) =="
if [ -f "$S/20261214-101010.ndjson" ]; then echo "OLD10D_STILL_THERE (expect gone)"; else echo "OLD10D_PRUNED ok"; fi
if [ -f "$S/20261220-090000.ndjson" ]; then echo "OLD4D_KEPT ok"; else echo "OLD4D_GONE (expect kept)"; fi
curl -s 'http://127.0.0.1:8420/api/v1/sessions?token=demo1234' \
  | python3 -c 'import sys,json;d=json.load(sys.stdin);print("retention:",d.get("retention"));print("sessions:",[s["sid"] for s in d.get("sessions",[])])'
echo KEEP_CHECK_DONE