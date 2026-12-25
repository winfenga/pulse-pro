#!/usr/bin/env bash
# 查 Go 标准库 windows/amd64 Syscall 汇编约定（一次性诊断脚本）
set -e
GOROOT=$(go env GOROOT)
echo "GOROOT=$GOROOT"
ls "$GOROOT/src/syscall/" | grep -i "windows_amd64" || true
echo "---- asm_windows_amd64.s Syscall ----"
sed -n '/TEXT ·Syscall(SB)/,/^RET/p' "$GOROOT/src/syscall/asm_windows_amd64.s" 2>/dev/null | head -40
echo "---- syscall_windows.go Syscall ----"
grep -n -A12 "^func Syscall(" "$GOROOT/src/syscall/syscall_windows.go" | head -30
echo "---- LazyProc.Call ----"
grep -n -A16 "func (p \*LazyProc) Call(" "$GOROOT/src/syscall/syscall_windows.go" | head -24