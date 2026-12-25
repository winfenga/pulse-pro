//go:build windows

// svcmin2：x/sys/windows/svc 版最小服务（M8 排障：raw syscall 全被 SCM 孤儿化后的 blessed 路径）。
// sc create SvcMin2 binPath=... ; sc start ; sc stop。
package main

import (
	"log"
	"time"

	"golang.org/x/sys/windows/svc"
)

type svcHandler struct{}

func (h *svcHandler) Execute(args []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		req, ok := <-requests
		if !ok {
			return false, 0
		}
		log.Printf("svcmin2 req cmd=%d", req.Cmd)
		switch req.Cmd {
		case svc.Stop, svc.Shutdown:
			changes <- svc.Status{State: svc.StopPending}
			time.Sleep(2 * time.Second)
			changes <- svc.Status{State: svc.Stopped}
			return false, 0
		case svc.Interrogate:
			changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
		}
	}
}

func main() {
	err := svc.Run("SvcMin2", &svcHandler{})
	log.Printf("svcmin2 svc.Run err=%v", err)
}
