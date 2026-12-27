#!/usr/bin/env python3
# m12-casts.py — 读 stdin 的 /api/v1/casts JSON，打印 tag/state/progress 摘要。
import json
import sys

d = json.load(sys.stdin)
for c in d.get("casts", []):
    p = c.get("progress") or {}
    print(c["castId"][:20], c.get("tag"), c.get("state"),
          p.get("kind"), p.get("quality"), p.get("pct"),
          "lastSeq=", c.get("lastSeq"))