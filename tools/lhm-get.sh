#!/usr/bin/env bash
# lhm-get.sh：下载并解压 LibreHardwareMonitor（GitHub 直连慢时走 WSL curl）。
set -eu
P=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
D=$P/tools/lhm
mkdir -p "$D"
cd "$D"
if [ ! -f LibreHardwareMonitor.exe ]; then
  curl -sL -o lhm.zip https://github.com/LibreHardwareMonitor/LibreHardwareMonitor/releases/download/v0.9.6/LibreHardwareMonitor.zip
  python3 - <<'PY'
import zipfile
zipfile.ZipFile('/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/tools/lhm/lhm.zip').extractall('/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/tools/lhm')
PY
  rm -f lhm.zip
fi
ls "$D" | head -20