#!/usr/bin/env bash
# 派生接口 vtbl 增量槽位（Controller2 / Environment2 / Environment3）
H=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/tools/webview2/WebView2.h
for T in ICoreWebView2Controller2 ICoreWebView2Environment2 ICoreWebView2Environment3; do
  echo "== $T =="
  awk -v t="$T" 'index($0, "typedef struct " t "Vtbl"){f=1} f{print} f && index($0, "} " t "Vtbl;"){exit}' "$H" | grep -oE '\*[A-Za-z0-9_]+ \)\(' | sed 's/[* )]//g' | nl -v0 -ba
done