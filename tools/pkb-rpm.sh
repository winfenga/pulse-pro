#!/usr/bin/env bash
# pkb-rpm.sh — rpm 构建 + 真装往返（M8 证据；与 deb 同源：/opt/pulse-pro + unit + 符号链接）。
set -eu
cd /mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
V=${V:-0.8.0}
go build -trimpath -ldflags "-s -w -X main.version=v${V}" -o pulsed ./cmd/pulsed
R=packaging/rpm
rm -rf "$R/BUILDROOT" "$R/RPMS" "$R/BUILD"
mkdir -p "$R/SOURCES" "$R/BUILD" "$R/RPMS"
cp pulsed "$R/SOURCES/pulsed"
cp packaging/deb/etc/systemd/system/pulsed.service "$R/SOURCES/pulsed.service"
# M12：提示词模板随包附带
cp docs/prompt-templates.md "$R/SOURCES/prompt-templates.md"
rpmbuild -bb --define "_topdir $(pwd)/$R" "$R/SPECS/pulse-pro.spec"
RPM=$(ls "$R"/RPMS/x86_64/pulse-pro-*.rpm | head -1)
ls -la "$RPM"
echo "=== install:"
pkill -f 'pulsed -addr 0.0.0.0:8420' 2>/dev/null || true
sleep 1
# 旧包 %preun 可能是坏宏（127 阻断 erase）→ --noscripts 兜底。
rpm -e --noscripts pulse-pro 2>/dev/null || true
# Ubuntu rpm db 只认 rpm 装的包（glibc/dash 归 dpkg）→ 自动依赖必不可满足 → --nodeps 常规。
rpm -ivh --nodeps "$RPM"
echo "=== rpm -ql:"; rpm -ql pulse-pro
echo "=== unit:"; systemctl is-enabled pulsed; systemctl is-active pulsed
true
sleep 2
echo "=== healthz:"; curl -s -m 3 http://127.0.0.1:8420/healthz || echo HEALTHZ_FAIL
echo "=== erase:"; rpm -e pulse-pro
systemctl is-active pulsed 2>&1 || true
