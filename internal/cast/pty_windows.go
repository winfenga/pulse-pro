//go:build windows

// pty_windows.go：Windows ConPTY（K.7 / S1 console injection spike）。
// CreatePseudoConsole 持有会话：hIn = 输入管（wrapper 写用户输入 → 子进程），
// hOut = 输出管（子进程输出 → wrapper 读 → 写回真实控制台 + 入队 ring）。
// 明确不用 AttachConsole 作主路线（attach 宿主在目标窗口关闭/Ctrl+C 时连带终止）；
// AttachConsole 仅用于 Ctrl+C 事件转发（瞬时 attach 子进程控制台 → 转发 → 还原）。
// 子进程创建：CreateProcess + PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE 属性列表（STARTUPINFOEX）。
// Unicode：控制台路径走 ReadConsoleW/WriteConsoleW（CHarSet.Unicode 口径，中文/emoji 不乱码）。
package cast

import (
	"io"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	stillActive       = 259
	memCommit         = 0x00001000
	memReserve        = 0x00002000
	pageReadWrite     = 0x00000004
	ctrlCEvent        = 0
	ctrlBreakEvent    = 1
	ctrlCloseEvent    = 2
	ctrlLogoffEvent   = 5
	ctrlShutdownEvent = 6
	attachParentProc  = ^uintptr(0) // ATTACH_PARENT_PROCESS = (DWORD)-1
)

// STARTUPINFOEX（winbase.h）：StartupInfo(104) + Unused1(8) + AttributeList(8) + Unused2(8) = 128。
type startupInfoEX struct {
	si   windows.StartupInfo // @0  104B
	_    uint64              // @104 Unused1
	attr unsafe.Pointer      // @112 PPROC_ATTRIBUTE_LIST
	_    uint64              // @120 Unused2
}

// PROC_THREAD_ATTRIBUTE_LIST：Size(SIZE_T) + header{Attribute,Size,Value}。
type attrList struct {
	size uint64 // @0
	hdr  struct {
		attribute uint32  // @8
		size      uint32  // @12
		value     uintptr // @16
	}
}

var (
	modk32             = windows.NewLazySystemDLL("kernel32.dll")
	procSetCtrlHandler = modk32.NewProc("SetConsoleCtrlHandler")
	procAttachConsole  = modk32.NewProc("AttachConsole")
	procFreeConsole    = modk32.NewProc("FreeConsole")
)

var gCtrl struct {
	pid    uint32
	proc   windows.Handle
	busy   uint32
	closed uint32
}

var ctrlCB = syscall.NewCallback(func(ctrlType uint32) uintptr {
	onCtrlEvent(ctrlType)
	return 1 // 已处理（wrapper 不随宿主 Ctrl+C 立即退出，等子进程收尸）
})

func onCtrlEvent(t uint32) {
	if atomic.SwapUint32(&gCtrl.busy, 1) == 1 {
		return
	}
	defer atomic.StoreUint32(&gCtrl.busy, 0)
	pid := atomic.LoadUint32(&gCtrl.pid)
	if pid == 0 || atomic.LoadUint32(&gCtrl.closed) == 1 {
		return
	}
	switch t {
	case ctrlCEvent, ctrlBreakEvent:
		// 转发 CTRL_C_EVENT 到子进程（子进程挂在 pseudo console 上）
		procAttachConsole.Call(uintptr(pid))
		windows.GenerateConsoleCtrlEvent(t, 0)
		procFreeConsole.Call()
		procAttachConsole.Call(attachParentProc)
		// 兜底：2s 未退 → TerminateProcess(130)，不遗留孤儿（K.3）
		go func() {
			time.Sleep(2 * time.Second)
			var code uint32
			windows.GetExitCodeProcess(gCtrl.proc, &code)
			if code == stillActive {
				windows.TerminateProcess(gCtrl.proc, 130)
			}
		}()
	case ctrlCloseEvent, ctrlLogoffEvent, ctrlShutdownEvent:
		procAttachConsole.Call(uintptr(pid))
		windows.GenerateConsoleCtrlEvent(ctrlCloseEvent, 0)
		procFreeConsole.Call()
		procAttachConsole.Call(attachParentProc)
	}
}

func consoleSize() windows.Coord {
	h, _ := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE)
	if h != 0 && h != windows.InvalidHandle {
		var csbi windows.ConsoleScreenBufferInfo
		if windows.GetConsoleScreenBufferInfo(h, &csbi) == nil {
			w := int(csbi.Size.X)
			hh := int(csbi.Size.Y)
			if w > 0 && hh > 0 {
				return windows.Coord{X: int16(w), Y: int16(hh)}
			}
		}
	}
	return windows.Coord{X: 120, Y: 30}
}

func envBlock() *uint16 {
	s := strings.Join(os.Environ(), "\x00") + "\x00"
	u, _ := syscall.UTF16FromString(s)
	if len(u) == 0 {
		return nil
	}
	return &u[0]
}

func cmdlinePtr(args []string) *uint16 {
	var b strings.Builder
	for i, a := range args {
		if i > 0 {
			b.WriteByte(' ')
		}
		if a == "" {
			b.WriteString(`""`)
			continue
		}
		if !strings.ContainsAny(a, " \t\"") {
			b.WriteString(a)
			continue
		}
		b.WriteByte('"')
		b.WriteString(strings.ReplaceAll(a, `"`, `\"`))
		b.WriteByte('"')
	}
	u, _ := syscall.UTF16FromString(b.String())
	if len(u) == 0 {
		return nil
	}
	return &u[0]
}

func spawnPlatform(o *SpawnOpts) (*ChildHandle, error) {
	var inR, inW, outR, outW windows.Handle
	windows.CreatePipe(&inR, &inW, nil, 0)
	windows.CreatePipe(&outR, &outW, nil, 0)

	var hpc windows.Handle
	if err := windows.CreatePseudoConsole(consoleSize(), inR, outW, 0, &hpc); err != nil {
		return nil, err
	}
	// 属性列表（VirtualAlloc；PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE）
	listAddr, err := windows.VirtualAlloc(0, 64, memCommit|memReserve, pageReadWrite)
	if err != nil {
		windows.ClosePseudoConsole(hpc)
		return nil, err
	}
	al := (*attrList)(unsafe.Pointer(listAddr))
	al.size = 8 + 16
	al.hdr.attribute = windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE
	al.hdr.size = 8
	al.hdr.value = uintptr(hpc)

	siex := &startupInfoEX{}
	siex.si.Cb = uint32(unsafe.Sizeof(*siex)) // 128 → CreateProcess 读 AttributeList
	siex.attr = unsafe.Pointer(al)

	pi := &windows.ProcessInformation{}
	ce := windows.CreateProcess(nil, cmdlinePtr(o.Args), nil, nil, false,
		windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_NO_WINDOW,
		envBlock(), nil, &siex.si, pi)
	if ce != nil {
		windows.VirtualFree(listAddr, 0, 0x8000)
		windows.ClosePseudoConsole(hpc)
		return nil, ce
	}
	atomic.StoreUint32(&gCtrl.pid, pi.ProcessId)
	gCtrl.proc = pi.Process
	procSetCtrlHandler.Call(uintptr(ctrlCB), 1)

	inRW := os.NewFile(uintptr(inW), "cast-conpty-in")
	outRF := os.NewFile(uintptr(outR), "cast-conpty-out")
	windows.CloseHandle(inR)
	windows.CloseHandle(outW)

	done := make(chan struct{})
	var exitCode int
	go func() {
		var code uint32
		for {
			windows.GetExitCodeProcess(pi.Process, &code)
			if code != stillActive {
				exitCode = int(code)
				break
			}
			time.Sleep(30 * time.Millisecond)
		}
		windows.ClosePseudoConsole(hpc)
		atomic.StoreUint32(&gCtrl.closed, 1)
		close(done)
	}()

	// stdin 泵：原 stdin（控制台 ReadConsoleW / 管道直读）→ ConPTY 输入管
	go func() {
		hIn, _ := windows.GetStdHandle(windows.STD_INPUT_HANDLE)
		if hIn != 0 && hIn != windows.InvalidHandle {
			var mode uint32
			if windows.GetConsoleMode(hIn, &mode) == nil {
				buf := make([]uint16, 4096)
				for {
					var n uint32
					if windows.ReadConsole(hIn, &buf[0], uint32(len(buf)), &n, nil) != nil {
						break
					}
					if n > 0 {
						inRW.Write([]byte(string(utf16.Decode(buf[:n]))))
					}
				}
				inRW.Close()
				return
			}
		}
		if o.Stdin != nil {
			io.Copy(inRW, o.Stdin)
		}
		inRW.Close() // 关写端 → ConPTY 输入 EOF（K.4 coproc 教训）
	}()

	// stdout 泵：ConPTY 输出管 → 写回真实控制台（WriteConsoleW）+ ring('o')
	go func() {
		hOut, _ := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE)
		realConsole := hOut != 0 && hOut != windows.InvalidHandle
		if realConsole {
			var m uint32
			realConsole = windows.GetConsoleMode(hOut, &m) == nil
		}
		buf := make([]byte, 8192)
		for {
			n, e := outRF.Read(buf)
			if n > 0 {
				if realConsole {
					u := utf16.Encode([]rune(string(buf[:n])))
					var w uint32
					windows.WriteConsole(hOut, &u[0], uint32(len(u)), &w, nil)
				} else if o.Stdout != nil {
					o.Stdout.Write(buf[:n])
				}
				if o.Ring != nil {
					o.Ring.TryEnqueue('o', string(buf[:n]))
				}
			}
			if e != nil {
				break
			}
		}
		outRF.Close()
	}()

	h := &ChildHandle{Pid: int(pi.ProcessId)}
	h.Wait = func() int { <-done; return exitCode }
	h.Signal = func(sig os.Signal) {
		if sig == os.Interrupt {
			procAttachConsole.Call(uintptr(pi.ProcessId))
			windows.GenerateConsoleCtrlEvent(ctrlCEvent, 0)
			procFreeConsole.Call()
			procAttachConsole.Call(attachParentProc)
		} else {
			windows.TerminateProcess(pi.Process, 130)
		}
	}
	h.KillGroup = func() { windows.TerminateProcess(pi.Process, 130) }
	h.CloseInput = func() { inRW.Close() }
	return h, nil
}
