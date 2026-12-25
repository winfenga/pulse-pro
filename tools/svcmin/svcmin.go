//go:build windows

// svcmin：最小 Windows 服务复现（M8 排障：NOT_STOPPABLE / 1052）。
// 注册 → START_PENDING → RUNNING（accepted=3）→ 60s 后自报 STOPPED。
// sc create SvcMin binPath=... ; sc start ; sc query（看 STOPPABLE）；sc stop（看 ctrl 日志）。
package main

import (
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var (
	advDisp = syscall.NewLazyDLL("advapi32.dll").NewProc("StartServiceCtrlDispatcherW")
	advReg  = syscall.NewLazyDLL("advapi32.dll").NewProc("RegisterServiceCtrlHandlerExW")
	advReg1 = syscall.NewLazyDLL("advapi32.dll").NewProc("RegisterServiceCtrlHandlerW")
	advSet  = syscall.NewLazyDLL("advapi32.dll").NewProc("SetServiceStatus")
	k32Ctl  = syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")
)

type svcStatus struct {
	dwServiceType             uint32
	dwCurrentState            uint32
	dwWin32ExitCode           uint32
	dwServiceSpecificExitCode uint32
	dwCheckPoint              uint32
	dwWaitHint                uint32
	dwControlsAccepted        uint32
	padA                      uint32 // 扩展 28..40 全填 3：排除 SCM 读偏移假设
	padB                      uint32
	padC                      uint32
}

func log(format string, v ...any) {
	f, _ := os.OpenFile(`C:\Windows\Temp\svcmin.log`, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if f != nil {
		defer f.Close()
		fmt.Fprintf(f, "[%s] %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, v...))
	}
}

func set(h uintptr, state, hint uint32) {
	cp++
	st := svcStatus{dwServiceType: 0x10, dwCurrentState: state, dwCheckPoint: cp,
		dwWaitHint: hint, dwControlsAccepted: 3, padA: 3, padB: 3, padC: 3}
	r, _, e := advSet.Call(h, uintptr(unsafe.Pointer(&st)), 0)
	log("Set h=%d state=%d ret=%d err=%v size=%d bytes=%x", h, state, r != 0, e,
		unsafe.Sizeof(st), *(*[40]byte)(unsafe.Pointer(&st)))
}

var cp uint32
var svcH uintptr

// handlerEx 顶层函数（非闭包）：隔离 NewCallback 闭包 thunk 嫌疑。
func handlerEx(ctrl uint32, et, ev, ctx uintptr) uintptr {
	log("ctrl=%d h=%d", ctrl, svcH)
	switch ctrl {
	case 1: // STOP
		set(svcH, 3, 3000)
		go func() { time.Sleep(2 * time.Second); set(svcH, 1, 0) }()
	case 3: // INTERROGATION
		set(svcH, 4, 0)
	}
	return 0
}

// handlerEx1 非 Ex 版（HANDLER_ROUTINE：单参）：隔离「26H2 Ex 注册路径」假设。
func handlerEx1(ctrl uint32) uintptr {
	log("ctrl1=%d", ctrl)
	if ctrl == 1 {
		set(svcH, 3, 3000)
		go func() { time.Sleep(2 * time.Second); set(svcH, 1, 0) }()
	}
	return 0
}

func main() {
	log("svcmin enter")
	name, _ := syscall.UTF16PtrFromString("SvcMin")
	type tableEntry struct {
		name uintptr
		proc uintptr
	}
	table := [2]tableEntry{
		{uintptr(unsafe.Pointer(name)),
			syscall.NewCallback(func(ctrl uint32, svcNamePtr **uint16) uintptr {
				// #40167 workaround（zx2c4）：runtime 装了 console ctrl handler，
				// 重置为默认，隔离「runtime hook 吃掉 SCM 控制投递」假设。
				k32Ctl.Call(0, 0)
				// 打印 SCM 传入的服务名（隔离「名字不匹配」假设），并用它注册。
				recv := ""
				if svcNamePtr != nil && *svcNamePtr != nil {
					recv = utf16PtrToStr(*svcNamePtr)
				}
				var regName *uint16 = name
				if svcNamePtr != nil && *svcNamePtr != nil {
					regName = *svcNamePtr
				}
				svcH, _, _ = advReg.Call(uintptr(unsafe.Pointer(regName)),
					syscall.NewCallback(handlerEx), 0, 0)
				h1, _, e1 := advReg1.Call(uintptr(unsafe.Pointer(regName)),
					syscall.NewCallback(handlerEx1), 0)
				set(svcH, 2, 1000)
				set(svcH, 4, 0)
				// 全部 I/O 延后：若 accepted 出现 → 回调内 I/O 触发线程迁移假设成立。
				log("callback fired; table name hardcoded=%q recv=%q ctrl=%d; registered h=%d h1=%d e1=%v",
					utf16PtrToStr(name), recv, ctrl, svcH, h1, e1)
				// 终判：进程自己查自己的记录（OpenService(recvName)）。
				selfQuery(recv)
				// 状态循环：SCM 的 cp 跟着变 → 报告生效；恒 0 → 会话/记录分裂。
				for i := 0; i < 10; i++ {
					time.Sleep(500 * time.Millisecond)
					set(svcH, 4, 0)
				}
				time.Sleep(120 * time.Second)
				set(svcH, 1, 0)
				return 0
			})},
		{0, 0},
	}
	r, _, e := advDisp.Call(uintptr(unsafe.Pointer(&table[0])))
	log("dispatcher r=%d err=%v", r != 0, e)
}

func utf16PtrToStr(p *uint16) string {
	if p == nil {
		return ""
	}
	s := (*[1 << 12]uint16)(unsafe.Pointer(p))
	n := 0
	for n < len(s) && s[n] != 0 {
		n++
	}
	return string(syscall.UTF16ToString(s[:n]))
}

func selfQuery(name string) {
	adv := syscall.NewLazyDLL("advapi32.dll")
	osm, open, qss := adv.NewProc("OpenSCManagerW"), adv.NewProc("OpenServiceW"), adv.NewProc("QueryServiceStatusEx")
	scm, _, _ := osm.Call(0, 0, 1)
	np, _ := syscall.UTF16PtrFromString(name)
	h, _, _ := open.Call(scm, uintptr(unsafe.Pointer(np)), 0xF001F)
	type stEx struct {
		t, s, a, w, se, cp, hint uint32
	}
	buf := make([]byte, 1024)
	st := (*stEx)(unsafe.Pointer(&buf[0]))
	st.t = 0x10
	var got uint32
	r, _, e2 := qss.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), 1024, uintptr(unsafe.Pointer(&got)))
	log("selfQuery %q open=%d qss=%d err=%v state=%d accepted=%d cp=%d", name, h != 0, r != 0, e2,
		st.s, st.a, st.cp)
}
