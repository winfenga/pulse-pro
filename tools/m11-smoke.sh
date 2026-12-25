#!/usr/bin/env bash
# M11/M12 冒烟：构建 + :8460 mock 实例 + pulse-run 投影 + casts REST + top/why
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
cd "$D" || exit 1
export GOCACHE=/root/.cache/go-build
export GOPATH=/root/go
go build -o /tmp/pulsed ./cmd/pulsed || exit 1
go build -o /tmp/pulsecast ./cmd/pulsecast || exit 1
pkill -x pulsed; sleep 0.3
rm -rf /tmp/pulse-m11
nohup /tmp/pulsed -addr 127.0.0.1:8460 -provider mock -token m11tok -data /tmp/pulse-m11 >/tmp/m11-svc.log 2>&1 &
sleep 1.2
echo "== cast run =="
/tmp/pulsecast --url http://127.0.0.1:8460 --token m11tok --tag smoke -- \
  sh -c 'echo hello-cast; seq 1 3; echo "66%|██████░░░░| 6/10 [00:03<00:02, 2.1it/s]" >&2' 
echo "rc=$?"
sleep 0.8
echo "== casts list =="
curl -s "http://127.0.0.1:8460/api/v1/casts?token=m11tok" | python3 -m json.tool | head -40
echo "== snapshot =="
CID=$(curl -s "http://127.0.0.1:8460/api/v1/casts?token=m11tok" | python3 -c 'import sys,json;print(json.load(sys.stdin)["casts"][0]["castId"])')
curl -s "http://127.0.0.1:8460/api/v1/casts/$CID/snapshot?token=m11tok" | python3 -m json.tool | head -30
echo "== replay (frames) =="
curl -s "http://127.0.0.1:8460/api/v1/casts/$CID?token=m11tok" | python3 -c 'import sys,json;d=json.load(sys.stdin);print("frames=",d["frameCount"],"gaps=",d["gaps"],"quality=",d["meta"].get("progress",{}).get("quality"))'
echo "== pulsecast tty =="
/tmp/pulsecast tty
echo "== pulsecast parse (4 kinds) =="
printf '%s\n' ' 12%|█▎        | 12/100 [00:01<00:07, 11.5it/s]' '[3/7] Step 3/7' '█░░░░░░░ 40%' 'Downloading: 45%|████ | 4.5/10 [00:02<00:03, 1.8MB/s]' 'plain log line hello' | python3 -c '
import sys, json
for line in sys.stdin:
    print(json.dumps(line.rstrip("\n")))
' | /tmp/pulsecast parse
echo "== pulse top (head) =="
/tmp/pulsed top -provider mock -top 3 2>&1 | head -25
echo "== pulse why (head) =="
/tmp/pulsed why -provider mock 2>&1 | head -20
echo "== agent snapshot casts =="
curl -s "http://127.0.0.1:8460/api/v1/agent/snapshot?token=m11tok&compact=1" | python3 -c 'import sys,json;d=json.load(sys.stdin);print(json.dumps(d["data"]["casts"],ensure_ascii=False)[:400])'
echo "== M11_SMOKE_DONE =="