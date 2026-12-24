#!/usr/bin/env python3
"""M2 冒烟用：从 stdin 读 REST JSON 并打印关键行（避开 shell 引号嵌套坑 §2.10）。
用法：curl -s ... | python3 tools/m2-proc.py [procs|phist]
"""
import json
import sys

mode = sys.argv[1] if len(sys.argv) > 1 else "procs"
d = json.load(sys.stdin)
if mode == "procs":
    print("total:", d.get("total"))
    for p in d.get("processes", [])[:8]:
        print(f'{p["pid"]:>6} {p["name"][:16]:16s} cpu={p["cpuPercent"]:6.1f} '
              f'rss={p["memRssBytes"]/2**20:8.1f}MB pss={p.get("memPssBytes", 0)/2**20:8.1f}MB '
              f'thr={p.get("threads", 0)} io_r={p.get("ioReadBytes", 0)} io_w={p.get("ioWriteBytes", 0)}')
else:
    print("keys:", d.get("availableKeys"))
    for s in d.get("series", []):
        print(f'pid={s["pid"]} {s["name"]} latest={s["latest"]:.2f} pts={len(s["points"])} est={s["estimate"]}')