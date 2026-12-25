#!/usr/bin/env bash
# tools/m9-dom.sh — flame+probe 机位 dump-dom 诊断
set -u
S=/snap/bin/chromium
U='http://127.0.0.1:8420/?token=demo1234&probe=1&edit=1&layout=layouts%2Fgame-layout.json&fx=cinematic&bartexture=flame'
$S --headless=new --no-sandbox --disable-gpu --virtual-time-budget=9000 --dump-dom "$U" 2>/dev/null > /tmp/fp-dom.html
wc -c /tmp/fp-dom.html
grep -oE '<title>[^<]*' /tmp/fp-dom.html
grep -oE 'probe-out.{0,460}' /tmp/fp-dom.html | head -c 700
echo
grep -oE 'bt-(fill|cap|note|flame)[^ >]*' /tmp/fp-dom.html | sort | uniq -c