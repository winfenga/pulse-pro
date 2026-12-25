#!/usr/bin/env bash
# 接手复验补充：sessions GET + 实例开销快照（坑 29：与复验同轮跑完）
set -u
echo "== sessions GET (:8420) =="
curl -s -o /tmp/hb-sessions.json -w 'code=%{http_code} bytes=%{size_download}\n' 'http://127.0.0.1:8420/api/v1/sessions?token=demo1234' -m 8
python3 - <<'PY'
import json
d=json.load(open('/tmp/hb-sessions.json'))
print('sessions:',len(d.get('sessions',[])),'retention:',d.get('retention'))
PY
echo "== overhead snapshot =="
for p in 8420 8421 8422; do
  printf "%s " "$p"
  curl -s -m 5 "http://127.0.0.1:8420/api/v1/store/stats?token=demo1234" -o /dev/null -w 'stats=%{http_code}\n' 2>/dev/null || echo stats=n/a
  break
done
ps -o pid,pcpu,rss,etime,cmd -C pulsed 2>/dev/null | head -6
echo "HANDOVER_CHECK_DONE"