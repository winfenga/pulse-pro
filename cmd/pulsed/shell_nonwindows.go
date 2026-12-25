//go:build !windows

package main

// 非 Windows 桩（M8 托盘/服务 = Windows 形态；SRS E.4 双平台：Linux 走 systemd，见 install.sh）。
import "pulsepro/internal/model"

func traySupported() bool                                   { return false }
func startTray(store *model.Store, url string, exit func()) {}
func svcRun(o *options) (bool, error)                       { return false, nil }
