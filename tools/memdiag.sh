#!/usr/bin/env bash
# memdiag.sh — 环满内存归因：8425 stats 行 + 各实例 ring/heap。
set -u
echo "=== 8425 stats (linux -debug):"
grep "stats:" /tmp/pulse-8425.log 2>/dev/null | tail -4
echo "=== 8425 tick (last):"
grep "tick:" /tmp/pulse-8425.log 2>/dev/null | tail -2
echo "=== 8421 data dir size:"
du -sh /tmp/pulse-data2 2>/dev/null
ls /tmp/pulse-data2 2>/dev/null | head
echo "=== sessions/tdb sizes 8421:"
du -sh /tmp/pulse-data2/* 2>/dev/null | head -8
echo "=== 8425 data dir:"
du -sh /tmp/pulse-m8dbg 2>/dev/null