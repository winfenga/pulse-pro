#!/usr/bin/env bash
# pkb-deb2.sh — deb 往返尾段：healthz + 卸 + purge（pkb-deb.sh 的 is-active 截断补跑）。
set -u
sleep 2
echo "=== healthz:"; curl -s -m 3 http://127.0.0.1:8420/healthz || echo HEALTHZ_FAIL
echo "=== unit active:"; systemctl is-active pulsed || true
echo "=== remove + purge:"
dpkg -r pulse-pro
systemctl is-active pulsed 2>&1 || true
dpkg --purge pulse-pro
ls /etc/systemd/system/pulsed.service 2>&1 || echo "unit purged OK"
dpkg -l pulse-pro 2>&1 | tail -2 || true