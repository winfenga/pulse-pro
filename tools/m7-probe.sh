#!/usr/bin/env bash
# m7-probe.sh：WSL -> Windows 端口连通性自检（m7-shots 前置）。
GW=$(ip route | awk '/default/ {print $3}')
for ip in "$GW" 100.66.122.112; do
  echo -n "$ip: "
  curl -s -m 3 "http://$ip:8450/healthz" || echo FAIL
  echo
done