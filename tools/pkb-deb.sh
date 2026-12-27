#!/usr/bin/env bash
# pkb-deb.sh — deb 构建 + 真装往返（M8 证据）：build → dpkg -i → unit 起 → healthz → 卸 → purge。
# /mnt/c 是 drvfs（无元数据 → 目录恒 777，dpkg-deb 拒）→ 暂存 /tmp（ext4）构建再拷回。
set -eu
cd /mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
V=${V:-0.8.0}
go build -trimpath -ldflags "-s -w -X main.version=v${V}" -o pulsed ./cmd/pulsed
rm -rf packaging/deb/opt; mkdir -p packaging/deb/opt/pulse-pro packaging/deb/usr/bin
cp pulsed packaging/deb/opt/pulse-pro/pulsed
ln -sf /opt/pulse-pro/pulsed packaging/deb/usr/bin/pulsed
# M12：提示词模板随包附带（K.6 / prompt-templates.md）
mkdir -p packaging/deb/usr/share/pulse
cp docs/prompt-templates.md packaging/deb/usr/share/pulse/prompt-templates.md
mkdir -p dist
rm -f "dist/pulse-pro_${V}_amd64.deb"
STAGE=/tmp/pulse-deb-stage
rm -rf "$STAGE"; mkdir -p "$STAGE"
cp -r packaging/deb "$STAGE/deb"
find "$STAGE/deb" -type d -exec chmod 755 {} +
find "$STAGE/deb" -type f -exec chmod 644 {} +
chmod 755 "$STAGE/deb/DEBIAN/postinst" "$STAGE/deb/DEBIAN/prerm" "$STAGE/deb/DEBIAN/postrm"
chmod 755 "$STAGE/deb/opt/pulse-pro/pulsed"
dpkg-deb --build --root-owner-group "$STAGE/deb" "dist/pulse-pro_${V}_amd64.deb"
ls -la "dist/pulse-pro_${V}_amd64.deb"
echo "=== install (yield 8420 to unit):"
pkill -f 'pulsed -addr 0.0.0.0:8420' 2>/dev/null || true
sleep 1
dpkg -i "dist/pulse-pro_${V}_amd64.deb"
echo "=== dpkg -L:"; dpkg -L pulse-pro
echo "=== unit:"; systemctl is-enabled pulsed; systemctl is-active pulsed
true
sleep 2
echo "=== healthz:"; curl -s -m 3 http://127.0.0.1:8420/healthz || echo HEALTHZ_FAIL
echo "=== remove + purge roundtrip:"
dpkg -r pulse-pro
systemctl is-active pulsed 2>&1 || true
dpkg --purge pulse-pro
ls /etc/systemd/system/pulsed.service 2>&1 || echo "unit purged OK"
