#!/usr/bin/env bash
# M9 后端验收：embed 探测/快照/官方 + control + prometheus/pdf 导出 + 布局 v2 归一 + WS 帧
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
cd "$D" || exit 1
export GOCACHE=/root/.cache/go-build GOPATH=/root/go
B=http://127.0.0.1:8420
T=demo1234
echo "== restart :8420 with m9 binary =="
pkill -x pulsed-m9 2>/dev/null
old=$(pgrep -f 'pulsed -addr 0.0.0.0:8420' | head -1)
[ -n "$old" ] && kill "$old"
sleep 1
nohup /tmp/pulsed-m9 -addr 0.0.0.0:8420 -provider mock -token $T -data /tmp/pulse-data >/tmp/m9.log 2>&1 &
sleep 3
echo "== embed/official =="
curl -s "$B/api/v1/embed/official?token=$T" | python3 -c 'import sys,json;d=json.load(sys.stdin);print(len(d["official"]),"official:",[o["provider"] for o in d["official"]])'
echo "== embed/probe allowlist empty -> blocked =="
curl -s "$B/api/v1/embed/probe?token=$T&url=https://example.com" | python3 -c 'import sys,json;e=json.load(sys.stdin)["embed"];print(e["status"],"|",e["note"][:50])'
echo "== layout with allowlist -> POST normalize check =="
curl -s -X POST "$B/api/v1/layouts?token=$T&name=m9-embed" -d '{"layoutId":"m9-embed","name":"M9 嵌入","components":[{"id":"w1","type":"web_panel","title":"X"}]}' >/dev/null
curl -s "$B/api/v1/layouts?token=$T&name=m9-embed.json" | python3 -c 'import sys,json;d=json.load(sys.stdin);print("security.embed:",sorted(d.get("security",{}).get("embed",{}).keys()));print("flair.barTexture.preset:",d.get("flair",{}).get("barTexture",{}).get("preset"));print("comp embed:",d["components"][0].get("embed",{}).get("mode"),d["components"][0].get("embed",{}).get("status"))'
echo "== embed/probe allowlist hit -> embeddable / official =="
curl -s -X POST "$B/api/v1/layouts?token=$T&name=m9-embed2" -d '{"layoutId":"m9-embed2","security":{"embed":{"allowlist":["https://example.com","https://grafana.internal:3000"]}},"components":[]}' >/dev/null
curl -s "$B/api/v1/embed/probe?token=$T&url=https://example.com" | python3 -c 'import sys,json;e=json.load(sys.stdin)["embed"];print("example.com:",e["status"],e["suggestedMode"],"|",e["note"][:40])'
curl -s "$B/api/v1/embed/probe?token=$T&url=https://grafana.internal:3000" | python3 -c 'import sys,json;e=json.load(sys.stdin)["embed"];print("grafana:",e["status"],e["suggestedMode"],"|",e["officialEmbedUrl"][:40])'
echo "== embed/snapshot (chromium) =="
curl -s "$B/api/v1/embed/snapshot?token=$T&url=https://example.com" | python3 -c 'import sys,json;d=json.load(sys.stdin);print("enabled:",d.get("enabled"),"path:",d.get("path",""),"err:",str(d.get("error",""))[:60])'
ls -l /tmp/pulse-data/embed/ 2>/dev/null | head -3
echo "== export prometheus =="
curl -s "$B/api/v1/export?token=$T&format=prometheus&keys=cpu.total.util" | head -6
echo "== export pdf =="
curl -s -o /tmp/m9-report.pdf "$B/api/v1/export?token=$T&format=pdf&keys=cpu.total.util,memory.used.percent"
head -c 8 /tmp/m9-report.pdf | od -c | head -1; wc -c </tmp/m9-report.pdf
python3 -c 'd=open("/tmp/m9-report.pdf","rb").read();print("has xref:",b"xref" in d,"has EOF:",b"%%EOF" in d)'
echo "== control flow =="
CT=$(curl -s -X POST "$B/api/v1/auth?token=$T" -d '{"purpose":"control"}' | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')
curl -s -X POST "$B/api/v1/control?token=$T" -d "{\"target\":\"interval\",\"op\":\"set_interval\",\"value\":2000,\"confirmToken\":\"$CT\"}" | python3 -c 'import sys,json;d=json.load(sys.stdin);print("control:",d.get("controlStatus"),d.get("note","")[:40])'
s1=$(curl -s "$B/healthz" | python3 -c 'import sys,json;print(json.load(sys.stdin)["seq"])')
sleep 3
s2=$(curl -s "$B/healthz" | python3 -c 'import sys,json;print(json.load(sys.stdin)["seq"])')
echo "seq delta over 3s at 2000ms interval: $((s2-s1)) (expect ~1-2)"
CT2=$(curl -s -X POST "$B/api/v1/auth?token=$T" -d '{"purpose":"control"}' | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')
curl -s -X POST "$B/api/v1/control?token=$T" -d "{\"target\":\"interval\",\"op\":\"set_interval\",\"value\":1000,\"confirmToken\":\"$CT2\"}" >/dev/null
echo "control no-confirm ->"
curl -s -X POST "$B/api/v1/control?token=$T" -d '{"target":"x","op":"set_fan_curve","value":1}' | python3 -c 'import sys,json;d=json.load(sys.stdin);print(d.get("errorType"),str(d.get("error",""))[:40])'
echo "== audit log =="
tail -4 /tmp/pulse-data/audit.log 2>/dev/null
echo "== WS frames =="
node "$D/tools/m9-ws.js" 8420 $T
echo "M9_VERIFY_DONE"