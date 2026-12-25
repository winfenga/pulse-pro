#!/usr/bin/env bash
# pkb-diag.sh — deb unit 失败诊断：journal + 端口 + pulse 用户。
set -u
journalctl -u pulsed --no-pager 2>&1 | tail -12
echo ===
ss -ltnp | grep -E '842[012]' | head
echo ===
ls -la /var/lib/pulse 2>&1 | head -3
id pulse 2>&1
ls -la /opt/pulse-pro/ 2>&1