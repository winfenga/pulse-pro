//go:build !windows

package cluster

import (
	"syscall"
	"unsafe"
)

// setsockoptInt：平台分支（Linux 的 fd 是 int，Windows 是 syscall.Handle）。
func setsockoptInt(fd uintptr, level, opt, val int) error {
	return syscall.SetsockoptInt(int(fd), level, opt, val)
}

// ipAddMembership：IP_ADD_MEMBERSHIP（Linux 走 SYS_SETSOCKOPT 裸调用）。
func ipAddMembership(fd uintptr, mreq *ipMR) {
	syscall.Syscall6(syscall.SYS_SETSOCKOPT, fd, syscall.IPPROTO_IP,
		syscall.IP_ADD_MEMBERSHIP, uintptr(unsafe.Pointer(mreq)),
		uintptr(unsafe.Sizeof(*mreq)), 0)
}
