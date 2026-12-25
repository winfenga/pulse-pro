#!/usr/bin/env python3
# m10-fixcgo4.py：gpointer 参数零 uintptr 化（_Ctype_gpointer = *[0]byte，vet unsafeptr 干净）。
#   gp：unsafe.Pointer 直转；菜单 data：堆内 int 指针（pulseMenuActivate 读 *(*int)(data)）。
import re
p = "/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/cmd/pulsed/shell_linux.go"
s = open(p, encoding="utf-8").read()
s2 = s.replace(
    "func gp(p unsafe.Pointer) C.gpointer { return C.gpointer(uintptr(p)) }",
    "func gp(p unsafe.Pointer) C.gpointer { return C.gpointer(unsafe.Pointer(p)) }")
assert s2 != s, "gp anchor"
s = s2
# 全局 idx 数组（菜单 userData）
s = s.replace(
    "var (\n\tlinuxWin  *C.GtkWindow",
    "var (\n\tshellMenuIdx [4]int // 菜单 userData：堆内 int（gpointer 零 uintptr 化）\n\tlinuxWin  *C.GtkWindow", 1)
assert "shellMenuIdx" in s, "idx var anchor"
# 菜单循环：填 idx + data 传指针
s = s.replace(
    """	for i, t := range shellTemplates {
		lb := C.CString(""",
    """	for i, t := range shellTemplates {
		shellMenuIdx[i] = i
		lb := C.CString(""", 1)
s = s.replace(
    "gcb? C.g_cb_menu, C.gpointer(uintptr(i)), nil, 0)",
    "C.g_cb_menu, C.gpointer(unsafe.Pointer(&shellMenuIdx[i])), nil, 0)")
s = s.replace(
    "C.g_cb_menu, C.gpointer(uintptr(i)), nil, 0)",
    "C.g_cb_menu, C.gpointer(unsafe.Pointer(&shellMenuIdx[i])), nil, 0)")
assert "shellMenuIdx[i])" in s, "menu data anchor"
# pulseMenuActivate：读堆内 int
s = s.replace(
    "i := int(uintptr(data))",
    "i := *(*int)(data)", 1)
assert "*(*int)(data)" in s, "menu cb anchor"
open(p, "w", encoding="utf-8").write(s)
print("M10_FXCGO4_OK")