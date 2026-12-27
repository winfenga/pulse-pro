#!/usr/bin/env bash
# m13-verify.sh：M13/M14 端点与 CLI 验证（WSL 内跑）
# 用法：bash tools/m13-verify.sh
set -u
cd "$(dirname "$0")/.."
export GOCACHE=${GOCACHE:-$HOME/.cache/go-build} GOPATH=${GOPATH:-$HOME/go}

echo "== build =="
go build -o /tmp/pulsed ./cmd/pulsed || exit 1

echo "== restart :8420 =="
pkill -x pulsed || true
sleep 0.5
nohup /tmp/pulsed -addr 0.0.0.0:8420 -provider mock -token demo1234 \
  -data "${PP_DATA:-/tmp/pulse-data-m13}" -agent-token agenttok123 >/tmp/pulsed-m13.log 2>&1 &
sleep 2

B=http://127.0.0.1:8420
T=demo1234
AT=agenttok123
pass=0; fail=0
run() { case "$1" in curl|/*|env) "$@" 2>&1 ;; *) curl -s "$@" 2>&1 ;; esac; }
chk() { # chk <name> <expected-substring> <cmd...>（curl 前缀可省）
  local name="$1" want="$2"; shift 2
  local out
  out=$(run "$@")
  if echo "$out" | grep -q "$want"; then
    pass=$((pass+1)); echo "PASS $name"
  else
    fail=$((fail+1)); echo "FAIL $name (want: $want)"; echo "$out" | head -c 400; echo
  fi
}

echo "== agent snapshot v2 信封 =="
chk snapshot.ok        '"status":"success"' "$B/api/v1/agent/snapshot?token=$T&compact=1"
chk snapshot.schema    '"schemaVersion":1' "$B/api/v1/agent/snapshot?token=$T&compact=1"
chk snapshot.auth401   '"errorType":"auth"' "$B/api/v1/agent/snapshot?compact=1"
chk snapshot.agenttok  '"status":"success"' "$B/api/v1/agent/snapshot?agent_token=$AT&compact=1"
chk snapshot.agenttok.bad '"errorType":"auth"' "$B/api/v1/agent/snapshot?agent_token=nope&compact=1"

echo "== scope / fields / sinceSeq / cursor =="
chk scope.metrics      '"metrics"' "$B/api/v1/agent/snapshot?token=$T&scope=metrics&compact=1"
chk scope.casts        '"casts"' "$B/api/v1/agent/snapshot?token=$T&scope=casts:read&compact=1"
chk scope.diagnostics  '"diagnostics"' "$B/api/v1/agent/snapshot?token=$T&scope=diagnostics&compact=1"
chk fields.trim        '"warnings"' "$B/api/v1/agent/snapshot?token=$T&scope=all&fields=metrics.value&compact=1"
SEQ=$(curl -s "$B/api/v1/agent/snapshot?token=$T&compact=1" | grep -o '"seq":[0-9]*' | head -1 | grep -o '[0-9]*')
chk sinceSeq.ok        '"status":"success"' "$B/api/v1/agent/snapshot?token=$T&sinceSeq=$SEQ&compact=1"
NC=$(curl -s "$B/api/v1/agent/snapshot?token=$T&scope=casts&compact=1" | grep -o '"nextCursor":"[^"]*"' | head -1 | sed 's/.*"nextCursor":"//;s/"$//')
chk cursor.ok          '"status":"success"' "$B/api/v1/agent/snapshot?token=$T&scope=casts&cursor=${NC:-0}&compact=1"
echo "  (seq=$SEQ nextCursor=${NC:-<empty>})"

echo "== audit tail =="
chk audit.ok           '"status":"success"' "$B/api/v1/audit?token=$T&limit=5"
chk audit.agententry   'agent_snapshot' "$B/api/v1/audit?token=$T&limit=10"

echo "== MCP JSON-RPC =="
chk mcp.toolslist      'pulse.get_snapshot' curl -s -X POST "$B/api/v1/mcp?token=$T" -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
chk mcp.reslist        'pulse://capabilities' curl -s -X POST "$B/api/v1/mcp?token=$T" -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":2,"method":"resources/list"}'
chk mcp.resread        '"contents"' curl -s -X POST "$B/api/v1/mcp?token=$T" -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"pulse://casts"}}'
chk mcp.call.snapshot  '"result"' curl -s -X POST "$B/api/v1/mcp?token=$T" -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"pulse.get_snapshot","arguments":{"scope":"metrics","compact":true}}}'
chk mcp.call.explain   'pulse.get_alerts' curl -s -X POST "$B/api/v1/mcp?token=$T" -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"pulse.explain","arguments":{"target":"cpu.total.util"}}}'

echo "== CLI：pulsed agent snapshot/query/audit =="
chk cli.snapshot       '"schemaVersion":1' /tmp/pulsed agent snapshot -addr 127.0.0.1:8420 -token $T -scope metrics -pretty=false
chk cli.query          '"status":"success"' /tmp/pulsed agent query diagnostics -addr 127.0.0.1:8420 -token $T -pretty=false
chk cli.query.posscope '"diagnostics"' /tmp/pulsed agent query diagnostics -addr 127.0.0.1:8420 -token $T -pretty=false
chk cli.audit          'agent_snapshot' /tmp/pulsed agent audit 8 -addr 127.0.0.1:8420 -token $T -pretty=false
chk cli.envtoken       '"status":"success"' env PULSE_TOKEN=$T /tmp/pulsed agent snapshot -addr 127.0.0.1:8420 -scope metrics -pretty=false
chk cli.401            '401' /tmp/pulsed agent snapshot -addr 127.0.0.1:8420 -pretty=false

echo "== 汇总：pass=$pass fail=$fail =="
[ "$fail" -eq 0 ] && echo M13-M14-VERIFY-OK || echo M13-M14-VERIFY-FAIL
