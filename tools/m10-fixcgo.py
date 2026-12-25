#!/usr/bin/env python3
# m10-fixcgo.py：shell_linux.go 信号连接参数批量替换（gp/gcb 形式）+ 助手插入。
import re, io, sys
p = "/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/cmd/pulsed/shell_linux.go"
s = open(p, encoding="utf-8").read()
# 1) 插入 gp/gcb 助手（gmenu 行后）
helper = '''func gmenu(p unsafe.Pointer) *C.GtkMenuShell { return (*C.GtkMenuShell)(p) }

// gp/gcb：g_signal_connect_data 参数（tools/m10-cgotest 探针实测）：
// instance/data = gpointer（C.gpointer(uintptr)）；c_handler = GCallback = *[0]byte
// （C 函数值 unsafe.Pointer 直转；GTK_* 宏与 //export 的 C.name 直引均不可解析）。
func gp(p unsafe.Pointer) C.gpointer { return C.gpointer(uintptr(p)) }
func gcb(fn unsafe.Pointer) *[0]byte { return (*[0]byte)(fn) }
'''
s2 = re.sub(r'func gmenu\(p unsafe\.Pointer\) \*C\.GtkMenuShell \{ return \(\*C\.GtkMenuShell\)\(p\) \}\n', helper, s, count=1)
assert s2 != s, "gmenu helper anchor"
s = s2
# 2) instance 参数 gw( → gp(
n1 = s.count("C.g_signal_connect_data(gw(unsafe.Pointer(")
s = s.replace("C.g_signal_connect_data(gw(unsafe.Pointer(", "C.g_signal_connect_data(gp(unsafe.Pointer(")
# 3) c_handler：C.gpointer(uintptr(unsafe.Pointer(C.pulse_tramp_X))) → gcb(unsafe.Pointer(C.pulse_tramp_X))
s, n2 = re.subn(r'C\.gpointer\(uintptr\(unsafe\.Pointer\((C\.pulse_tramp_\w+)\)\)\)', r'gcb(unsafe.Pointer(\1))', s)
print(f"instance gw->gp: {n1}; c_handler -> gcb: {n2}")
open(p, "w", encoding="utf-8").write(s)
print("M10_FXCGO_OK")