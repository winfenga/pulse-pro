#!/usr/bin/env bash
set -u
pkill -f 'addr 0.0.0.0:842' 2>/dev/null
sleep 0.5
PULSE_MDNS_DEBUG=1 nohup /tmp/pulsed -addr 0.0.0.0:8423 -provider mock -token hubtok -node pulse-hub -mdns-every 5 -data /tmp/pulse-hub >/tmp/p-8423.log 2>&1 &
PULSE_MDNS_DEBUG=1 nohup /tmp/pulsed -addr 0.0.0.0:8424 -provider linux -token leaf1 -node pulse-leaf -mdns-every 5 -data /tmp/pulse-leaf >/tmp/p-8424.log 2>&1 &
sleep 12
echo "== hub mdns lines: $(grep -c mdns /tmp/p-8423.log)"
echo "== leaf mdns lines: $(grep -c mdns /tmp/p-8424.log)"
grep mdns /tmp/p-8424.log | head -4
echo "== leaf nodes"
curl -s 'http://127.0.0.1:8424/api/v1/nodes?token=leaf1' | python3 /mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/tools/m5-nodes.py leaf
echo "== hub nodes"
curl -s 'http://127.0.0.1:8423/api/v1/nodes?token=hubtok' | python3 /mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/tools/m5-nodes.py nodes
echo MDNS_DEBUG_DONE