#!/usr/bin/env bash
# install.sh — 服务器安装（M6 打包发布 / 附录 E.4）：二进制 + systemd unit。
# 用法：PREFIX=/usr/local SRC=./pulsed bash install.sh
set -eu
PREFIX=${PREFIX:-/usr/local}
SRC=${SRC:-./pulsed}
TOKEN=${TOKEN:-demo1234}
[ -f "$SRC" ] || { echo "缺二进制：SRC=$SRC（先 make build）"; exit 1; }
install -Dm755 "$SRC" "$PREFIX/bin/pulsed"
id -u pulse >/dev/null 2>&1 || useradd -r -s /usr/sbin/nologin pulse
cat > /etc/systemd/system/pulsed.service <<EOF
[Unit]
Description=Pulse Pro hardware monitor (SRS)
After=network.target

[Service]
ExecStart=$PREFIX/bin/pulsed -addr 0.0.0.0:8420 -token $TOKEN -data /var/lib/pulse
Restart=on-failure
User=pulse

[Install]
WantedBy=multi-user.target
EOF
mkdir -p /var/lib/pulse
systemctl daemon-reload
echo "已安装：$PREFIX/bin/pulsed + /etc/systemd/system/pulsed.service"
echo "启用：systemctl enable --now pulsed"