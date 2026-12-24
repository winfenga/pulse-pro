#!/usr/bin/env bash
# 会话数上限验证（§6.15③）：-session-keep-days 0 -session-max 2
# 种 3 个旧会话（12-01/02/03），起 :8425 限时实例，断言只剩最新 2 个 + 当前。
set -u
S=/tmp/pulse-keep2/sessions
mkdir -p "$S"
for s in 20261201-100000 20261202-100000 20261203-100000; do
  printf '{"meta":1,"sid":"%s","node":"t","platform":"linux","start":0,"intervalMs":1000}\n' "$s" > "$S/$s.ndjson"
done
echo "== seeded =="; ls "$S"
(timeout 8 /tmp/pulsed -addr 127.0.0.1:8425 -provider mock -token kt \
  -data /tmp/pulse-keep2 -session-keep-days 0 -session-max 2 >/tmp/keep2.log 2>&1 &)
sleep 3
curl -s 'http://127.0.0.1:8425/api/v1/sessions?token=kt' | python3 -c '
import sys, json
d = json.load(sys.stdin)
sids = [s["sid"] for s in d["sessions"]]
print("sessions:", sids)
print("retention:", d["retention"])
ok = ("20261201-100000" not in sids) and ("20261203-100000" in sids) and ("20261202-100000" in sids)
print("MAXKEEP_OK" if ok else "MAXKEEP_FAIL")
'
echo KEEP_MAX_DONE