//go:build !windows && !linux

package main

import "log"

// 非 Windows/Linux（darwin 等）壳桩：如实回报（SRS E.7：macOS 非首发；接口与协议预留）。
// Windows = shell_windows.go（WebView2 纯 syscall）；Linux = shell_linux.go（WebKitGTK cgo）。

func shellSupported() bool { return false }

func startShell(cfg *shellConfig) {
	log.Printf("shell stub: %s 无原生引擎（template=%s engine=%s）——H.6 口径：web/快照链路照旧",
		cfg.base, cfg.tmplID, cfg.engine)
}
