#!/usr/bin/env bash
# pkgfix.sh — 补尾换行（dpkg-deb 严格）+ 重跑 deb 往返。
set -u
cd /mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
for f in $(find packaging -type f); do
  [ -n "$(tail -c1 "$f")" ] && echo "" >> "$f"
done
echo NORMALIZED
bash tools/pkb-deb.sh 2>&1 | tail -45