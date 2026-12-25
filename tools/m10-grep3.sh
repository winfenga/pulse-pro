#!/usr/bin/env bash
H=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/tools/webview2/WebView2.h
echo "== typedef/close lines for Environment vtbl =="
grep -n 'typedef struct ICoreWebView2EnvironmentVtbl\|^} ICoreWebView2EnvironmentVtbl;' "$H"
echo "== 44455-44500 =="
sed -n '44455,44500p' "$H" | cat -A | sed -n '1,46p' | cut -c1-120