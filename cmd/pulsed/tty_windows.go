//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func isattyStdout() bool {
	var m uint32
	return windows.GetConsoleMode(windows.Handle(os.Stdout.Fd()), &m) == nil
}
