#!/usr/bin/env bash
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
cd "$D" || exit 1
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
gofmt -l internal/model/
go build -o /tmp/pulsed-m9 ./cmd/pulsed && echo BUILD_OK
pkill -x pulsed-m9 2>/dev/null; sleep 1
nohup /tmp/pulsed-m9 -addr 0.0.0.0:8420 -provider mock -token demo1234 -data /tmp/pulse-data >/tmp/m9.log 2>&1 &
sleep 3
time curl -s 'http://127.0.0.1:8420/api/v1/sessions?token=demo1234' -o /tmp/m9-sess.json
python3 - <<'PY'
import json
d=json.load(open('/tmp/m9-sess.json'))
for s in d['sessions']:
    print(s['sid'],'samples=',s['samples'],'procs=',s['procs'],'bytes=',s['bytes'],'active=',s['active'])
PY
echo "SESS_DONE"