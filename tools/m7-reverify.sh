#!/usr/bin/env bash
# m7-reverify.sh：M7 后全量复验（§7）：双实例 + reverify + WS 自检 + 截图存证
set -u
P=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
bash "$P/tools/restart-m2.sh" 2>&1 | tail -6
echo "=== reverify ==="
bash "$P/tools/reverify.sh" 2>&1 | tail -30
echo "=== ws selftest ==="
node "$P/tools/ws_selftest.js" 2>&1 | tail -6
echo "=== shoot ==="
bash "$P/tools/shoot.sh" 2>&1 | tail -8