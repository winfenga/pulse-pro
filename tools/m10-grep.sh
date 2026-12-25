#!/usr/bin/env bash
H=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/tools/webview2/WebView2.h
grep -n 'IID_ICoreWebView2EnvironmentOptions = ' "$H"
S=$(grep -n 'typedef struct ICoreWebView2EnvironmentOptionsVtbl' "$H" | cut -d: -f1)
E=$(awk -v s="$S" 'NR>=s && /^\}/ {print NR; exit}' "$H")
sed -n "${S},${E}p" "$H" | grep -oE '\*[A-Za-z0-9_]+ \)\(' | sed 's/[* )]//g' | nl -v0 -ba