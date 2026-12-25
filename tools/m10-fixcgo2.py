#!/usr/bin/env python3
# m10-fixcgo2.py：trampoline 函数值 → void* 包装（vet「possible misuse of unsafe.Pointer」消除）。
import re
p = "/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro/cmd/pulsed/shell_linux.go"
s = open(p, encoding="utf-8").read()
# preamble：void* 包装助手（函数指针 → void*，Go 侧 unsafe.Pointer(void*) 合法）
wrap = '''static void pulse_tramp_exit(GtkWidget *w, gpointer d) { pulseExit(w, d); }

static void *pulse_cb_destroy(void) { return (void *)pulse_tramp_destroy; }
static void *pulse_cb_menu(void) { return (void *)pulse_tramp_menu; }
static void *pulse_cb_state(void) { return (void *)pulse_tramp_state; }
static void *pulse_cb_msg(void) { return (void *)pulse_tramp_msg; }
static void *pulse_cb_reload(void) { return (void *)pulse_tramp_reload; }
static void *pulse_cb_exit(void) { return (void *)pulse_tramp_exit; }
'''
s2 = re.sub(r'static void pulse_tramp_exit\(GtkWidget \*w, gpointer d\) \{ pulseExit\(w, d\); \}\n', wrap, s, count=1)
assert s2 != s, "tramp_exit anchor"
s = s2
s, n = re.subn(r'gcb\(unsafe\.Pointer\((C\.pulse_tramp_\w+)\)\)',
               lambda m: "gcb(unsafe.Pointer(C.%s()))" % m.group(1).replace("pulse_tramp_", "pulse_cb_"), s)
print("wrapped:", n)
open(p, "w", encoding="utf-8").write(s)
print("M10_FXCGO2_OK")