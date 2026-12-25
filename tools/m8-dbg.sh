#!/usr/bin/env bash
# m8-dbg.sh：linux 调试实例（:8425，-debug），M8 开销证据用（tick 分拍计时 + 环/堆统计）。
# 坑 13/20：复杂重定向走脚本文件，不走 pwsh 双引号通道。
set -u
pkill -f 'addr 0.0.0.0:8425' 2>/dev/null
sleep 1
nohup /tmp/pulsed -addr 0.0.0.0:8425 -provider linux -token dbg -data /tmp/pulse-m8dbg -debug >/tmp/pulse-8425.log 2>&1 &
sleep 3
printf '8425 '
curl -s -m 3 http://127.0.0.1:8425/healthz
echo
grep -c 'tick:' /tmp/pulse-8425.log || true