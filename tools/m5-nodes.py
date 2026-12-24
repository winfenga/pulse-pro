#!/usr/bin/env python3
"""M5 冒烟用：打印 /api/v1/nodes 概要（避开 shell 引号嵌套，坑 13）。
用法：curl -s ... | python3 tools/m5-nodes.py [nodes]
"""
import json
import sys

mode = sys.argv[1] if len(sys.argv) > 1 else "nodes"
d = json.load(sys.stdin)
if mode == "nodes":
    print("self:", d.get("self"), "enabled:", d.get("enabled"))
    for n in d.get("nodes", []):
        cpu = n.get("cpuUtil")
        pw = n.get("powerCpu")
        print(f'  {n["nodeId"]:12s} origin={n["origin"]:6s} platform={n.get("platform")} '
              f'cpu={cpu} power={pw} alerts={n.get("alerts")} seq={n.get("seq")} '
              f'procs={n.get("processCount")} top={n.get("topProcess")} url={n.get("url")}')
else:
    for n in d.get("nodes", []):
        print(f'  {n["nodeId"]:12s} origin={n["origin"]:6s} url={n.get("url")}')