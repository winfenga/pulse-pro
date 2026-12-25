#!/usr/bin/env bash
# vtable 槽位核实：typedef struct XVtbl { ... } XVtbl; 区间内方法顺序（IUnknown 占 0..2）
H=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/tools/webview2/WebView2.h
for T in ICoreWebView2Controller ICoreWebView2Environment ICoreWebView2Settings ICoreWebView2WebMessageReceivedEventArgs ICoreWebView2; do
  echo "== $T =="
  awk -v t="$T" '
    index($0, "typedef struct " t "Vtbl") { f = 1 }
    f { print }
    f && index($0, "} " t "Vtbl;") { exit }
  ' "$H" | grep -oE '\*[A-Za-z0-9_]+ \)\(' | sed 's/[* )]//g' | nl -v0 -ba
done