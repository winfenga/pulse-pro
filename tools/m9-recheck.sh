#!/usr/bin/env bash
# M9 复核：快照目录（坑 7）+ 图片端点 + 间隔动态变更干净复核
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
cd "$D" || exit 1
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
B=http://127.0.0.1:8420
T=demo1234
gofmt -l internal/server/ internal/model/ cmd/
go build -o /tmp/pulsed-m9 ./cmd/pulsed && echo REBUILD_OK
pkill -x pulsed-m9 2>/dev/null; sleep 1
nohup /tmp/pulsed-m9 -addr 0.0.0.0:8420 -provider mock -token $T -data /tmp/pulse-data >/tmp/m9.log 2>&1 &
sleep 3
echo "== snapshot (坑 7 fix) =="
curl -s "$B/api/v1/embed/snapshot?token=$T&url=https://example.com" | python3 -c 'import sys,json;d=json.load(sys.stdin);print("enabled:",d.get("enabled"),"path:",d.get("path"),"img:",d.get("imageUrl","")[:50])'
ls -l /root/pulse-embed/ 2>/dev/null | head -3
echo "== image endpoint =="
curl -s -o /tmp/m9-snap.png -w 'code=%{http_code} type=%{content_type} bytes=%{size_download}\n' "$B/api/v1/embed/image?token=$T&url=https://example.com"
file /tmp/m9-snap.png 2>/dev/null || head -c 8 /tmp/m9-snap.png | od -c | head -1
echo "== interval dynamic (seq delta) =="
seqset() { # $1=ms
  CT=$(curl -s -X POST "$B/api/v1/auth?token=$T" -d '{"purpose":"control"}' | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')
  curl -s -X POST "$B/api/v1/control?token=$T" -d "{\"target\":\"interval\",\"op\":\"set_interval\",\"value\":$1,\"confirmToken\":\"$CT\"}" >/dev/null
  sleep 1.2
  a=$(curl -s "$B/healthz" | python3 -c 'import sys,json;print(json.load(sys.stdin)["seq"])')
  sleep 6
  b=$(curl -s "$B/healthz" | python3 -c 'import sys,json;print(json.load(sys.stdin)["seq"])')
  echo "interval=${1}ms -> seq delta over 6s: $((b-a))"
}
seqset 1000
seqset 3000
seqset 1000
echo "M9_RECHECK_DONE"