#!/usr/bin/env bash
# pkb-appimage.sh — AppImage 构建 + 解包运行证据（M8；FUSE 不可用时如实记录）。
set -eu
cd /mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
V=${V:-0.8.0}
TOOL=/tmp/appimagetool
if [ ! -x "$TOOL" ]; then
  curl -sL -o "$TOOL" https://github.com/AppImage/AppImageKit/releases/download/continuous/appimagetool-x86_64.AppImage
  chmod +x "$TOOL"
fi
go build -trimpath -ldflags "-s -w -X main.version=v${V}" -o pulsed ./cmd/pulsed
A=packaging/appimage/AppDir
rm -rf "$A"; mkdir -p "$A/usr/bin" "$A/usr/share/applications"
cp pulsed "$A/usr/bin/pulsed"
cp packaging/appimage/pulse-pro.desktop "$A/usr/share/applications/"
# M12：提示词模板随包附带
mkdir -p "$A/usr/share/pulse"
cp docs/prompt-templates.md "$A/usr/share/pulse/prompt-templates.md"
# appimagetool 要求 desktop 在 AppDir 根（Icon 缺失仅警告）。
cp packaging/appimage/pulse-pro.desktop "$A/pulse-pro.desktop"
cp packaging/appimage/AppRun "$A/AppRun"; chmod +x "$A/AppRun"
# 图标（appimagetool 硬要求 pulse-pro.png 在 AppDir 根；tools/pkgicon.sh 生成）。
bash tools/pkgicon.sh >/dev/null 2>&1 || true
cp packaging/appimage/pulse-pro.png "$A/pulse-pro.png" 2>/dev/null || true
mkdir -p dist
ARCH=x86_64 "$TOOL" "$A" "dist/Pulse-Pro-${V}-x86_64.AppImage" && echo TOOL_OK || echo TOOL_FAIL
ls -la dist/ 2>/dev/null || true
echo "=== extract + run evidence:"
rm -rf /tmp/appimg-extract
cd /tmp/appimg-extract 2>/dev/null || mkdir -p /tmp/appimg-extract && cd /tmp/appimg-extract
"/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/dist/Pulse-Pro-${V}-x86_64.AppImage" --appimage-extract >/dev/null 2>&1 || echo EXTRACT_FAIL
ls squashfs-root/usr/bin/pulsed 2>&1 || true
./squashfs-root/usr/bin/pulsed -provider mock -addr 127.0.0.1:8461 -token appimg -data /tmp/appimg-data >/tmp/appimg-run.log 2>&1 &
RPID=$!
sleep 2
curl -s -m 3 http://127.0.0.1:8461/healthz || echo APPIMG_HEALTHZ_FAIL
kill $RPID 2>/dev/null || true
