#!/usr/bin/env bash
# m10-fetch-wv2.sh：拉取 WebView2 SDK nupkg，抽取 C++ 头（vtable 依据）与 x64 WebView2Loader.dll。
# 产物：tools/webview2/{WebView2.h,WebView2Internal.h,WebView2EnvironmentOptions.h,WebView2Loader.dll}
# 来源：NuGet Microsoft.Web.WebView2 1.0.4402.50（与宿主 Evergreen runtime 159.0.4402.x 同系）
set -eu
P=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
V=1.0.4402.50
cd /tmp
[ -f webview2.nupkg ] || curl -sL -o webview2.nupkg "https://www.nuget.org/api/v2/package/Microsoft.Web.WebView2/$V"
mkdir -p "$P/tools/webview2"
python3 - "$P" <<'PY'
import sys, zipfile, os
P = sys.argv[1]
z = zipfile.ZipFile('/tmp/webview2.nupkg')
want = {
    'build/native/include/WebView2.h': 'WebView2.h',
    'build/native/include/WebView2EnvironmentOptions.h': 'WebView2EnvironmentOptions.h',
    'runtimes/win-x64/native/WebView2Loader.dll': 'WebView2Loader.dll',
}
hit = {k: False for k in want}
for n in z.namelist():
    if n in want:
        data = z.read(n)
        out = os.path.join(P, 'tools', 'webview2', want[n])
        with open(out, 'wb') as f:
            f.write(data)
        hit[n] = True
        print(f"{want[n]:32s} {len(data):>9d} B  <- {n}")
missing = [k for k, v in hit.items() if not v]
if missing:
    print("MISSING:", missing)
    print("--- nupkg candidates:")
    for n in z.namelist():
        if n.endswith(('.h', '.dll')):
            print("   ", n)
    sys.exit(1)
PY
ls -la "$P/tools/webview2/"