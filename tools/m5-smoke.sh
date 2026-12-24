#!/usr/bin/env bash
# M5 冒烟：hub(:8423) + leaf(:8424 push) + mDNS 互见 + 只读分享 token
set -u
ROOT=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
cd "$ROOT" || exit 1
go vet ./... && go build -o /tmp/pulsed ./cmd/pulsed || exit 1
pkill -f 'addr 0.0.0.0:842' 2>/dev/null
sleep 0.5
nohup /tmp/pulsed -addr 0.0.0.0:8423 -provider mock -token hubtok -node pulse-hub -data /tmp/pulse-hub >/tmp/p-8423.log 2>&1 &
nohup /tmp/pulsed -addr 0.0.0.0:8424 -provider linux -token leaf1 -node pulse-leaf -data /tmp/pulse-leaf \
  -peer http://127.0.0.1:8423 -peer-token hubtok >/tmp/p-8424.log 2>&1 &
sleep 18
H=http://127.0.0.1:8423
echo "--- nodes on hub (:8423)"
curl -s "$H/api/v1/nodes?token=hubtok" | python3 "$ROOT/tools/m5-nodes.py" nodes
echo "--- leaf (:8424) 自己的 nodes（应只有 self + mdns 发现 hub）"
curl -s 'http://127.0.0.1:8424/api/v1/nodes?token=leaf1' | python3 "$ROOT/tools/m5-nodes.py" leaf
echo "--- 只读分享 token"
SH=$(curl -s -X POST "$H/api/v1/auth?token=hubtok" -d '{"ttlS":600}' | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')
echo "share=$SH"
curl -s -o /dev/null -w 'metrics with share token: %{http_code}\n' "$H/api/v1/metrics?token=$SH"
curl -s -o /dev/null -w 'metrics bad token:        %{http_code}\n' "$H/api/v1/metrics?token=nope"
echo "--- ingest 手动 POST（模拟第三方节点）"
curl -s -X POST "$H/api/v1/ingest?token=hubtok" -H 'Content-Type: application/json' \
  -d '{"nodeId":"manual-x","platform":"linux","samples":[{"ts":1,"metricKey":"cpu.total.util","value":42.0,"unit":"%","quality":"available","source":"proc"}],"alerts":2}' | head -c 200
echo
echo M5_SMOKE_DONE
