//go:build windows

package main

// Windows 服务形态（M8 / E.4：前台 / 托盘 / 服务三选一）。x/sys/windows/svc（blessed 路径）。
// 安装：sc create PulsePro binPath= "<pulsed.exe> -service -addr 0.0.0.0:8420 -token ..." start= auto
// 卸载：sc delete PulsePro（uninstall.ps1 一并处理）。
// 语义：svc.Run 的 dispatcher；非 SCM 环境回 ERROR_FAILED_SERVICE_CONTROLLER_CONNECT(1063)
// → 调用方回落前台形态。
//
// M8 实测（Win11 26H2 / build 26300）：raw syscall 序列（StartServiceCtrlDispatcherW +
// RegisterServiceCtrlHandlerExW + SetServiceStatus）会被 SCM 整体孤儿化——SetServiceStatus
// ret=1 但 accepted/cp/handler 全不生效（NOT_STOPPABLE + sc stop 1052 + handler 零调用）；
// x/sys/svc 正常（STOPPABLE，stop → STOPPED）。#40167 的 console-ctrl 修复亦内置。

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows/svc"
)

const svcName = "PulsePro"

// pulseHandler：SCM → Execute → runMain（与前台/托盘形态共用）；Stop/Shutdown → stopCh → ctx cancel。
type pulseHandler struct{ o *options }

func (h *pulseHandler) Execute(args []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	svcLog("service Execute args=%v", args)
	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	stopCh := make(chan struct{})
	go func() {
		for {
			req, ok := <-requests
			if !ok {
				return
			}
			svcLog("service request cmd=%d", req.Cmd)
			switch req.Cmd {
			case svc.Stop, svc.Shutdown:
				select {
				case <-stopCh:
				default:
					close(stopCh)
				}
				return
			case svc.Interrogate:
				changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
			}
		}
	}()
	runMain(h.o, stopCh) // 采集至停止信号（runMain 内 ctx cancel → HTTP Shutdown → 返回）
	svcLog("service runMain returned")
	changes <- svc.Status{State: svc.StopPending}
	changes <- svc.Status{State: svc.Stopped}
	return false, 0
}

// svcRun 服务入口：dispatcher；1063（非 SCM）→ (false, nil)，调用方回落前台。
func svcRun(o *options) (bool, error) {
	err := svc.Run(svcName, &pulseHandler{o: o})
	if err == nil {
		return true, nil
	}
	var errno syscall.Errno
	if errors.As(err, &errno) && errno == 1063 {
		return false, nil
	}
	return false, err
}
