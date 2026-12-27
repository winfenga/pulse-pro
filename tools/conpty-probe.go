//go:build windows

// conpty-probe.go：ConPTY 承接路线对照探针（M12 诊断，坑 37-40 排查）。
// A：属性列表 0x20016（x/sys 常量）；D：属性列表 0x20021（winbase.h 记忆值）；
// H：无 pty、STARTUPINFOEX hStd* 显式管端；I/I2/I2b：子进程写文件/自报重定向。
// 结论沉淀见 HANDOVER 坑 37-40：ConPTY 持所有权、Peek 参数序、NO_WINDOW 抢 std 句柄。
// 用法：GOOS=windows go build -o conpty-probe.exe tools/conpty-probe.go && conpty-probe.exe
package main

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type startupInfoEX struct {
	si   windows.StartupInfo
	_    uint64
	attr unsafe.Pointer
	_    uint64
}

type attrList struct {
	size uint64
	hdr  struct {
		attribute uint32
		size      uint32
		value     uintptr
	}
}

// mkPipe 可继承管（坑 39：非继承管 → 子进程 std 句柄无效）
func mkPipe() (windows.Handle, windows.Handle) {
	var sa windows.SecurityAttributes
	sa.Length = uint32(unsafe.Sizeof(sa))
	sa.InheritHandle = 1
	var r, w windows.Handle
	if err := windows.CreatePipe(&r, &w, &sa, 0); err != nil {
		panic(err)
	}
	return r, w
}

var peekProc = syscall.NewLazyDLL("kernel32.dll").NewProc("PeekNamedPipe")

// peekAvail 返回输出管可用字节（坑 38：可用字节在第 5 参）
func peekAvail(h windows.Handle) (bool, uint32) {
	var av uint32
	r, _, _ := peekProc.Call(uintptr(h), 0, 0, 0, uintptr(unsafe.Pointer(&av)), 0)
	return r != 0, av
}

func run(tag string, route string, useAttr bool, useStd bool, attrID uint32, usePty bool) {
	inR, inW := mkPipe()
	outR, outW := mkPipe()
	var hpc windows.Handle
	if usePty {
		if err := windows.CreatePseudoConsole(windows.Coord{X: 100, Y: 30}, inR, outW, 0, &hpc); err != nil {
			fmt.Printf("%s %s: CreatePseudoConsole err=%v\n", tag, route, err)
			return
		}
	}
	siex := &startupInfoEX{}
	siex.si.Cb = uint32(unsafe.Sizeof(*siex))
	if useAttr {
		addr, err := windows.VirtualAlloc(0, 64, 0x3000, 0x04)
		if err != nil {
			fmt.Printf("%s %s: VirtualAlloc err=%v\n", tag, route, err)
			return
		}
		al := (*attrList)(unsafe.Pointer(addr))
		al.size = 24
		al.hdr.attribute = attrID
		al.hdr.size = 8
		al.hdr.value = uintptr(hpc)
		siex.attr = unsafe.Pointer(al)
	}
	if useStd {
		siex.si.StdInput = inR
		siex.si.StdOutput = outW
		siex.si.StdErr = outW
	}
	cmd := "cmd /c echo MARKER123"
	u, _ := syscall.UTF16FromString(cmd)
	pi := &windows.ProcessInformation{}
	// 坑 40：不带 CREATE_NO_WINDOW（它抢 std 句柄/伪控制台）
	ce := windows.CreateProcess(nil, &u[0], nil, nil, false,
		windows.CREATE_UNICODE_ENVIRONMENT, nil, nil, &siex.si, pi)
	if ce != nil {
		fmt.Printf("%s %s: CreateProcess err=%v\n", tag, route, ce)
		return
	}
	got := ""
	for i := 0; i < 20; i++ {
		time.Sleep(100 * time.Millisecond)
		ok, av := peekAvail(outR)
		if ok && av > 0 {
			buf := make([]byte, av)
			var nr uint32
			windows.ReadFile(outR, buf, &nr, nil)
			got = string(buf[:nr])
			break
		}
	}
	var code uint32
	windows.GetExitCodeProcess(pi.Process, &code)
	if usePty {
		windows.ClosePseudoConsole(hpc)
	}
	windows.CloseHandle(inR)
	windows.CloseHandle(inW)
	windows.CloseHandle(outR)
	windows.CloseHandle(outW)
	fmt.Printf("%s %s: exit=%d data=%q\n", tag, route, code, got)
}

func main() {
	run("A", "attr-0x20016", true, false, windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, true)
	run("D", "attr-0x20021", true, false, 0x00020021, true)
	run("H", "no-pty+std", false, true, 0, false)
	run("G", "attr21+std", true, true, 0x00020021, true)
}
