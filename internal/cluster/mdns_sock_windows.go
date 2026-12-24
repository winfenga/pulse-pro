//go:build windows

package cluster

import (
	"syscall"
	"unsafe"
)

var modws2_32 = syscall.NewLazyDLL("ws2_32.dll")
var procSetsockopt = modws2_32.NewProc("setsockopt")

// setsockoptInt：平台分支（Windows 的 fd 是 syscall.Handle）。
func setsockoptInt(fd uintptr, level, opt, val int) error {
	return syscall.SetsockoptInt(syscall.Handle(fd), level, opt, val)
}

// ipAddMembership：IP_ADD_MEMBERSHIP（Windows 走 ws2_32!setsockopt）。
func ipAddMembership(fd uintptr, mreq *ipMR) {
	procSetsockopt.Call(fd, syscall.IPPROTO_IP, syscall.IP_ADD_MEMBERSHIP,
		uintptr(unsafe.Pointer(mreq)), uintptr(unsafe.Sizeof(*mreq)))
}
