#!/usr/bin/env bash
S=/root/go/pkg/mod/golang.org/x/sys@v0.51.0
grep -rhn "func AttachConsole(\|func FreeConsole(\|func GetExitCodeProcess(\|func GetStdHandle(\|func VirtualAlloc(\|func VirtualFree(\|func GetConsoleScreenBufferInfo(\|func CommandLineToArgv(" $S/windows/*.go | head -10
echo "--- consts ---"
grep -rhn "STD_INPUT_HANDLE\s*=\|STD_OUTPUT_HANDLE\s*=\|STD_ERROR_HANDLE\s*=\|STILL_ACTIVE\s*=\|CREATE_UNICODE_ENVIRONMENT\s*=\|CREATE_NO_WINDOW\s*=\|MEM_COMMIT\s*=\|MEM_RELEASE\s*=\|PAGE_READWRITE\s*=\|ATTACH_PARENT_PROCESS" $S/windows/*.go | head -12
echo "--- unix TIOCSWINSZ/Winsize ---"
grep -rhn "TIOCSWINSZ\s*=\|type Winsize struct" $S/unix/zerrors_linux_amd64.go $S/unix/types_linux.go | head -4
echo done