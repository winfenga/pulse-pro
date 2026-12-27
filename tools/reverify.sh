#!/usr/bin/env bash
# 接手复验：格式化/静态检查/编译 + REST 端点 + WS 自检
# 用法（WSL 内或宿主 wsl -d Ubuntu -- bash 本文件）
set -u
# 仓库路径按脚本位置推导（PP_DIR 可覆盖）；GOCACHE/GOPATH 默认 $HOME 绝对路径
# （WSL 旧机按坑 1 显式传 GOCACHE=/root/.cache/go-build GOPATH=/root/go）
D=${PP_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}
cd "$D" || exit 1
export GOCACHE=${GOCACHE:-$HOME/.cache/go-build}
export GOPATH=${GOPATH:-$HOME/go}

echo "== gofmt =="
go fmt ./... >/dev/null 2>&1; gofmt -l .
echo "== go vet =="
go vet ./... 2>&1
echo "== build =="
go build -o /tmp/pulsed-reverify ./cmd/pulsed && echo "BUILD_OK"

echo "== REST =="
for u in \
  "healthz" \
  "api/v1/metrics?token=demo1234&keys=cpu.total.util" \
  "api/v1/processes?token=demo1234" \
  "api/v1/capabilities?token=demo1234" \
  "api/v1/agent/snapshot?token=demo1234&compact=1" \
  "api/v1/layouts?token=demo1234" \
  "api/v1/export?token=demo1234&format=csv&keys=cpu.total.util" \
  "api/v1/layouts?token=demo1234&name=game-layout.json" ; do
  code=$(curl -s -o /tmp/rv.out -w '%{http_code}' -m 5 "http://127.0.0.1:8420/$u")
  echo "$code  /$u  bytes=$(wc -c </tmp/rv.out)"
done

echo "== M2/M5 端点 =="
for u in \
  "api/v1/process-history?token=demo1234&key=process.cpu.util&limit=3" \
  "api/v1/history?token=demo1234&keys=cpu.total.util&step=5000" \
  "api/v1/nodes?token=demo1234" \
  "api/v1/auth?token=demo1234" ; do
  code=$(curl -s -o /tmp/rv4.out -w '%{http_code}' -m 5 "http://127.0.0.1:8420/$u")
  echo "$code  /$u  bytes=$(wc -c </tmp/rv4.out)"
done
curl -s -o /dev/null -w 'ingest POST %{http_code}\n' -X POST "http://127.0.0.1:8420/api/v1/ingest?token=demo1234" \
  -H 'Content-Type: application/json' \
  -d '{"nodeId":"rv-node","platform":"linux","samples":[{"ts":1,"metricKey":"cpu.total.util","value":1.0,"unit":"%","quality":"available","source":"proc"}]}' -m 5

echo "== M6 端点 =="
curl -s -o /tmp/rv5.out -w 'sessions GET %{http_code}\n' "http://127.0.0.1:8420/api/v1/sessions?token=demo1234" -m 5
SID=$(curl -s -X POST "http://127.0.0.1:8420/api/v1/sessions?token=demo1234" -d '{}' | python3 -c 'import sys,json;print(json.load(sys.stdin)["current"])')
curl -s -o /dev/null -w 'sessions replay %{http_code}\n' "http://127.0.0.1:8420/api/v1/sessions/replay?token=demo1234&id=$SID" -m 5
curl -s -o /dev/null -w 'sessions DEL %{http_code}\n' -X DELETE "http://127.0.0.1:8420/api/v1/sessions?token=demo1234&id=$SID" -m 5
curl -s "http://127.0.0.1:8421/api/v1/capabilities?token=wsltest" | python3 -c 'import sys,json;print("ebpf caps:",[(e["metricKey"],e["support"]) for e in json.load(sys.stdin)["entries"] if e["metricKey"].startswith("ebpf")])'

echo "== layouts POST/DELETE roundtrip =="
curl -s -o /dev/null -w 'POST %{http_code}\n' -X POST "http://127.0.0.1:8420/api/v1/layouts?token=demo1234&name=rv-test" -d @"$D/tools/m4-body.json" -m 5
# 回读用文件名（data: 前缀只用于页面 ?layout=data:<name>.json）
curl -s -o /tmp/rv2.out -w 'GET %{http_code} bytes=%{size_download}\n' "http://127.0.0.1:8420/api/v1/layouts?token=demo1234&name=rv-test.json" -m 5
curl -s -o /dev/null -w 'DEL %{http_code}\n' -X DELETE "http://127.0.0.1:8420/api/v1/layouts?token=demo1234&name=rv-test.json" -m 5

echo "== linux provider (:8421) =="
curl -s -o /tmp/rv3.out -w 'capabilities %{http_code} bytes=%{size_download}\n' "http://127.0.0.1:8421/api/v1/capabilities?token=wsltest" -m 5
grep -o '"[a-z.]*": *"[a-z]*"' /tmp/rv3.out 2>/dev/null | head -3
echo "== WS selftest =="
node "$D/tools/ws_selftest.js" 8420 demo1234 2>&1 | tail -8
echo "== REVERIFY_DONE =="