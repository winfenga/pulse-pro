#!/usr/bin/env bash
H=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/tools/webview2/WebView2.h
echo "== CreateCoreWebView2Controller =="
grep -n 'CreateCoreWebView2Controller\b' "$H" | grep -v FWD | head
echo "== GetCoreWebView2 =="
grep -n 'GetCoreWebView2\b' "$H" | grep -v FWD | head
echo "== context 39890-39940 (Controller2 vtbl) =="
sed -n '39908,39940p' "$H"