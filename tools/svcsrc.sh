#!/usr/bin/env bash
# 看 x/sys/svc 的 Run 源码（前台/服务分流语义）。
set -u
F=/root/go/pkg/mod/golang.org/x/sys@v0.51.0/windows/svc/service.go
ls -la "$F"
grep -n "func Run" -A 22 "$F"
echo ===
grep -n "1063\|FAILED_SERVICE\|isService" "$F" | head