#!/usr/bin/env bash
# 崩溃点前后日志取证（$1=上下文行数，默认 26）
L=/mnt/c/Users/wfsyb/AppData/Local/Temp/m10-win.err.log
CTX=${1:-26}
N=$(grep -an 'fault address' "$L" | head -1 | cut -d: -f1)
if [ -z "$N" ]; then echo NO_FAULT; tail -4 "$L"; exit 0; fi
sed -n "$((N-2)),$((N+CTX))p" "$L" | grep -aE 'shell_windows|syscall\.|runtime\.|main\.|Exception|fault|signal|goroutine' | head -20