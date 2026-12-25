#!/usr/bin/env python3
# m10-fixcgo3.py：preamble 回调改为函数指针变量（cgo 类型 *[0]byte = GCallback，探针实测），
# 调用点 gcb(C.pulse_cb_X()) → C.g_cb_X（零转换，vet 干净）。
import re
p = "/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/cmd/pulsed/shell_linux.go"
s = open(p, encoding="utf-8").read()
old = re.search(r'static void \*pulse_cb_destroy\(void\).*?pulse_tramp_exit; \}\n', s, re.S)
assert old, "pulse_cb block anchor"
new = '''// 函数指针变量（cgo 映射 *[0]byte = GCallback；g_signal_connect_data 直传，零转换）。
static void (*g_cb_destroy)(GtkWidget *, gpointer) = pulse_tramp_destroy;
static void (*g_cb_menu)(GtkWidget *, gpointer) = pulse_tramp_menu;
static void (*g_cb_state)(GtkWidget *, GdkEventWindowState *, gpointer) = pulse_tramp_state;
static void (*g_cb_msg)(WebKitUserContentManager *, WebKitJavascriptResult *, gpointer) = pulse_tramp_msg;
static void (*g_cb_reload)(GtkWidget *, gpointer) = pulse_tramp_reload;
static void (*g_cb_exit)(GtkWidget *, gpointer) = pulse_tramp_exit;
'''
s = s[:old.start()] + new + s[old.end():]
s, n = re.subn(r'gcb\(C\.pulse_cb_(\w+)\(\)\)', r'C.g_cb_\1', s)
print("call sites:", n)
# gcb 助手不再使用 → 删除（保留 gp）
s = s.replace("func gcb(fn unsafe.Pointer) *[0]byte { return (*[0]byte)(fn) }\n", "")
open(p, "w", encoding="utf-8").write(s)
print("M10_FXCGO3_OK")