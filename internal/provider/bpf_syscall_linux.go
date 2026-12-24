//go:build !windows

package provider

import (
	"runtime"
	"syscall"
)

// bpfSyscallPresent：bpf(2) 是否在位（BPF_PROG_GET_NEXT_ID 探针；ENOSYS = 内核未提供）。
func bpfSyscallPresent() bool {
	nr := map[string]int{"amd64": 321, "arm64": 280}[runtime.GOARCH]
	if nr <= 0 {
		return false
	}
	_, _, errno := syscall.Syscall(uintptr(nr), 12, 0, 0)
	return errno != syscall.ENOSYS
}
