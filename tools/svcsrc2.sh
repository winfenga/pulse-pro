#!/usr/bin/env bash
set -u
D=/root/go/pkg/mod/golang.org/x/sys@v0.51.0/windows
grep -rn "func StartServiceCtrlDispatcher" -A 12 "$D"/*.go | head -20
echo ===
grep -rln "FAILED_SERVICE_CONTROLLER" "$D" | head