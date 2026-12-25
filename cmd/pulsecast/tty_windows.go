//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func isatty(f *os.File) bool {
	if f == nil {
		return false
	}
	var m uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &m) == nil
}
