//go:build linux

package main

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

func isatty(f *os.File) bool {
	if f == nil {
		return false
	}
	var t unix.Termios
	_, _, e := unix.Syscall(unix.SYS_IOCTL, f.Fd(), unix.TCGETS, uintptr(unsafe.Pointer(&t)))
	return e == 0
}
