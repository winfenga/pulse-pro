//go:build linux

package main

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

func isattyStdout() bool {
	var t unix.Termios
	_, _, e := unix.Syscall(unix.SYS_IOCTL, os.Stdout.Fd(), unix.TCGETS, uintptr(unsafe.Pointer(&t)))
	return e == 0
}
