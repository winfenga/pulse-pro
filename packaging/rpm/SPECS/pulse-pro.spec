# pulse-pro.spec — M8 Linux rpm 分发（deb 同源：/opt/pulse-pro + systemd unit + /usr/bin 符号链接）。
# 构建：tools/pkb-rpm.sh（SOURCES 由脚本填充：pulsed + pulsed.service）。
%global debug_package %{nil}

Name:           pulse-pro
Version:        0.8.0
Release:        1%{?dist}
Summary:        Pulse Pro hardware monitor (SRS)
License:        GPL-3.0-only
URL:            https://github.com/wfsyb/pulse-pro
BuildArch:      x86_64

%description
Pulse Pro hardware monitor: single-binary system monitor with CPU/memory/
disk/GPU/NET metrics, process attribution, embedded Web UI + WebSocket
stream, time-series store with automatic downsampling, alert engine,
multi-node aggregation, tray (Windows) and systemd service (E.4).

%install
mkdir -p %{buildroot}/opt/pulse-pro %{buildroot}/usr/bin %{buildroot}/etc/systemd/system %{buildroot}/usr/share/pulse
install -m 755 %{_sourcedir}/pulsed %{buildroot}/opt/pulse-pro/pulsed
install -m 644 %{_sourcedir}/pulsed.service %{buildroot}/etc/systemd/system/pulsed.service
install -m 644 %{_sourcedir}/prompt-templates.md %{buildroot}/usr/share/pulse/prompt-templates.md
ln -sf /opt/pulse-pro/pulsed %{buildroot}/usr/bin/pulsed

%files
/opt/pulse-pro/pulsed
/etc/systemd/system/pulsed.service
/usr/bin/pulsed
/usr/share/pulse/prompt-templates.md

%post
id -u pulse >/dev/null 2>&1 || useradd -r -s /usr/sbin/nologin pulse
mkdir -p /var/lib/pulse
systemctl daemon-reload
# Ubuntu rpm 无 systemd 宏（%systemd_post 构建期不展开→127）→ 显式脚本片段。
if [ "$1" = 1 ]; then systemctl enable --now pulsed || true; fi

%preun
if [ "$1" = 0 ]; then systemctl disable --now pulsed || true; fi

%postun
systemctl daemon-reload || true
