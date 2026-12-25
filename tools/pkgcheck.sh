#!/usr/bin/env bash
# M8 打包环境体检：Makefile / packaging 结构 / WSL 工具链。
set -u
cd /mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
echo "=== Makefile:"; cat Makefile
echo "=== packaging tree:"; find packaging -type f 2>/dev/null | head -40
echo "=== tools:"
for t in dpkg-deb rpmbuild appimagetool fpm makeself; do printf "%-14s " "$t"; command -v "$t" || echo MISSING; done
echo "=== systemd:"; systemctl is-system-running 2>&1 | head -1
echo "=== os:"; grep PRETTY /etc/os-release