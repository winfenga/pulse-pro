# m10-vt3.py：从 WebView2.h / WebView2EnvironmentOptions.h 抽 vtable 槽序（0-based，IUnknown=0..2；体内首 virtual=槽 3）。
import re, sys

p = sys.argv[1]
p2 = sys.argv[2] if len(sys.argv) > 2 else p
L = {q: open(q, encoding="utf-8", errors="replace").read().splitlines() for q in (p, p2)}


def vt(iface, src):
    pat = r"^\s*%s\s*:\s*public" % iface
    i0 = next(i for i, l in enumerate(src) if re.match(pat, l))
    end = next(i for i in range(i0, len(src)) if src[i].strip() == "};")
    out = []
    for l in src[i0:end]:
        m = re.match(r"\s*virtual\s+(?:/\*.*?\*/\s*)*[\w:<>,\*\s]+?\s+(\w+)\s*\(", l)
        if m:
            out.append(m.group(1))
    return out


for iface, lo, hi, src in (
    ("ICoreWebView2", 0, 36, p),
    ("ICoreWebView2Controller", 0, 20, p),
    ("ICoreWebView2Settings", 0, 20, p),
    ("ICoreWebView2Environment", 0, 8, p),
    ("ICoreWebView2WebMessageReceivedEventArgs", 0, 8, p),
    ("ICoreWebView2EnvironmentOptions", 0, 16, p2),
):
    ms = vt(iface, L[src])
    print(f"== {iface} ({len(ms)} body virtuals)")
    for i, name in enumerate(ms):
        s = i + 3
        if lo <= s <= hi:
            print(f"  [{s}] {name}")