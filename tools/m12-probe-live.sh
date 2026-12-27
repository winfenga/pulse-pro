#!/usr/bin/env bash
# m12-probe-live.sh — 活 cast 期间跑 hello 探针：验证 hello state/chunk/progress 流。
set -u
cd /mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
nohup /tmp/pulsecast run --url http://127.0.0.1:8420 --token demo1234 --tag fe-probe -- \
  bash -c 'for i in 1 2 3 4 5 6 7 8 9 10; do echo "${i}0%|#### | ${i}/10"; sleep 0.5; done' \
  > /root/cast-fe3.log 2>&1 &
sleep 1
node tools/m12-hello-probe.js 8420 demo1234 6000