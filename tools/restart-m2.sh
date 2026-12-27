#!/usr/bin/env bash
# 用 M2 二进制重启三实例：mock :8420 / linux :8421 / mock+告警规则 :8422
set -u
# 仓库路径按脚本位置推导（PP_DIR 可覆盖）；GOCACHE/GOPATH 默认 $HOME 绝对路径（坑 1）
D=${PP_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}
export GOCACHE=${GOCACHE:-$HOME/.cache/go-build} GOPATH=${GOPATH:-$HOME/go}
cd "$D" || exit 1
go build -o /tmp/pulsed ./cmd/pulsed || exit 1
pkill -x pulsed; pkill -x pulsed-m2; pkill -x pulsed-m2-linux
sleep 0.5
nohup /tmp/pulsed -addr 0.0.0.0:8420 -provider mock -token demo1234 -data /tmp/pulse-data >/tmp/pulse-8420.log 2>&1 &
nohup /tmp/pulsed -addr 0.0.0.0:8421 -provider linux -token wsltest -data /tmp/pulse-data2 >/tmp/pulse-8421.log 2>&1 &
nohup /tmp/pulsed -addr 0.0.0.0:8422 -provider mock -token demo1234 -data /tmp/pulse-alerts \
  -alerts "$D/tools/m2-alert-rules.json" >/tmp/pulse-8422.log 2>&1 &
sleep 8
for p in 8420 8421 8422; do printf "%s " $p; curl -s -m 3 "http://127.0.0.1:$p/healthz"; echo; done
echo "--- alerts on :8422"
curl -s 'http://127.0.0.1:8422/api/v1/alerts?token=demo1234' | python3 -c 'import sys,json;d=json.load(sys.stdin);print("active:",len(d["active"]));[print(" ",a["level"],a["metricKey"],round(a["value"],1),a["message"][:90]) for a in d["active"]]'
echo RESTART_DONE