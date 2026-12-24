#!/usr/bin/env bash
# #16④：WSL→Windows :8450 连通性（网关 = Windows 宿主）
GW=$(ip route | awk '/default/ {print $3}')
echo "GW=$GW"
curl -s -m 5 "http://${GW}:8450/healthz"; echo " rc=$?"
curl -s -m 5 "http://${GW}:8450/api/v1/capabilities?token=wintest" | head -c 120; echo