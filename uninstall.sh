#!/usr/bin/env bash
# uninstall.sh — 服务器卸载（M8 / E.4 / 验收 E「无残留」）：systemd unit + 二进制 + pulse 用户 + 数据目录。
# 用法：PREFIX=/usr/local KEEP_DATA=1 bash uninstall.sh   （KEEP_DATA=1 保留 /var/lib/pulse 数据目录）
set -eu
PREFIX=${PREFIX:-/usr/local}
KEEP_DATA=${KEEP_DATA:-0}
systemctl disable --now pulsed 2>/dev/null || true
rm -f /etc/systemd/system/pulsed.service
rm -f "$PREFIX/bin/pulsed"
systemctl daemon-reload 2>/dev/null || true
id -u pulse >/dev/null 2>&1 && { userdel pulse 2>/dev/null || true; }
if [ "$KEEP_DATA" != "1" ]; then rm -rf /var/lib/pulse; fi
echo "已卸载：systemd unit + $PREFIX/bin/pulsed + pulse 用户$([ "$KEEP_DATA" = 1 ] && echo '（数据目录保留）' || echo ' + /var/lib/pulse')"