#!/usr/bin/env bash
# pkgicon.sh — AppDir 图标 pulse-pro.png 256x256（Go stdlib；appimagetool 硬要求）。
set -u
cd /mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
OUT=packaging/appimage/pulse-pro.png
go run ./tools/pkgicon "$OUT" && ls -la "$OUT" || echo ICON_FAIL