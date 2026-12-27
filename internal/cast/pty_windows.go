//go:build windows

// pty_windows.go：Windows 子进程承接（K.7 / S1 console injection spike）。
//
// 路线史（M12 验收 E 实测定案，坑 37-41）：
//   - 首选 ConPTY（CreatePseudoConsole + PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE=0x00020016）：
//     本 VM（Win11 26300）上属性列表不生效（子进程 isatty=false、输出管零字节，
//     tools/conpty-probe.go 路线 A/D/G 全 NO_DATA 而 MARKER 落父 stdout），
//     真机行为待验；常量与布局按 windows-rs/hcsshim 核实无误。
//   - 定案路线：**可继承管 + STARTUPINFOEX hStd***（坑 39/40：管须 inheritable；
//     CREATE_NO_WINDOW 会抢 std 句柄——探针 I2 False vs I2b True）。
//     代价：子进程 stdout 为管道 → isatty=false（tqdm 等关进度条），Win 平台如实记录。
//   - stdin/stdout/stderr 三管独立（stderr 不并入 stdout，K.3）；退出码/信号透传同 Linux 口径。
package cast

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func dbgOn() bool { return os.Getenv("PULSE_CAST_DEBUG") == "1" }

var (
	modk32             = windows.NewLazySystemDLL("kernel32.dll")
	procSetCtrlHandler = modk32.NewProc("SetConsoleCtrlHandler")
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
	case 0, 1: // CTRL_C_EVENT / CTRL_BREAK_EVENT：管道路线无控制台可 attach → 直接 TerminateProcess(130)
		go func() {
			time.Sleep(2 * time.Second)
			var code uint32
			windows.GetExitCodeProcess(gCtrl.proc, &code)
			if code == 259 {
				windows.TerminateProcess(gCtrl.proc, 130)
			}
		}()
		windows.TerminateProcess(gCtrl.proc, 130)
	}
}

// inheritPipe 可继承管（坑 39）
func inheritPipe() (windows.Handle, windows.Handle) {
	var sa windows.SecurityAttributes
	sa.Length = uint32(unsafe.Sizeof(sa))
	sa.InheritHandle = 1
	var r, w windows.Handle
	windows.CreatePipe(&r, &w, &sa, 0)
	return r, w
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

func envBlock() *uint16 {
	s := strings.Join(os.Environ(), "\x00") + "\x00"
	u, _ := syscall.UTF16FromString(s)
	if len(u) == 0 {
		return nil
	}
	return &u[0]
}

func spawnPlatform(o *SpawnOpts) (*ChildHandle, error) {
	tSpawn := time.Now()
	inR, inW := inheritPipe()   // 子进程 stdin 读端 / wrapper 写端
	outR, outW := inheritPipe() // wrapper 读端 / 子进程 stdout 写端
	errR, errW := inheritPipe() // wrapper 读端 / 子进程 stderr 写端

	si := &windows.StartupInfo{}
	si.Cb = uint32(unsafe.Sizeof(*si)) // 104；坑 40：不用 EX/cb=128 配 attr
	si.StdInput = inR
	si.StdOutput = outW
	si.StdErr = errW

	pi := &windows.ProcessInformation{}
	// 坑 40：CREATE_NO_WINDOW 会抢 std 句柄 → 不带
	ce := windows.CreateProcess(nil, cmdlinePtr(o.Args), nil, nil, true,
		windows.CREATE_UNICODE_ENVIRONMENT, envBlock(), nil, si, pi)
	if ce != nil {
		return nil, ce
	}
	if dbgOn() {
		fmt.Fprintf(os.Stderr, "[cast-dbg] t=%v CreateProcess pid=%d inR=%#x outW=%#x errW=%#x\n",
			time.Since(tSpawn), pi.ProcessId, uint64(inR), uint64(outW), uint64(errW))
	}
	atomic.StoreUint32(&gCtrl.pid, pi.ProcessId)
	gCtrl.proc = pi.Process
	procSetCtrlHandler.Call(uintptr(ctrlCB), 1)

	inRW := os.NewFile(uintptr(inW), "cast-pipe-in")
	windows.CloseHandle(inR)
	pumpsDone := make(chan struct{})

	done := make(chan struct{})
	var exitCode int
	go func() {
		var code uint32
		for {
			windows.GetExitCodeProcess(pi.Process, &code)
			if code != 259 {
				exitCode = int(code)
				break
			}
			time.Sleep(30 * time.Millisecond)
		}
		atomic.StoreUint32(&gCtrl.closed, 1)
		close(done)
	}()

	// stdin 泵：原 stdin → 子进程 stdin 管
	go func() {
		if o.Stdin != nil {
			io.Copy(inRW, o.Stdin)
		}
		inRW.Close() // 关写端 → 子进程 stdin EOF（K.4 coproc 教训）
	}()

	// stdout 泵：子进程 stdout 管 → 写回原目标 + ring('o')
	go func() {
		rf := os.NewFile(uintptr(outR), "cast-pipe-out")
		io.Copy(io.MultiWriter(writeTo(o.Stdout), ringSink(o.Ring, 'o')), rf)
		rf.Close()
	}()
	// stderr 泵：独立通道（K.3，不并入 stdout）
	go func() {
		rf := os.NewFile(uintptr(errR), "cast-pipe-err")
		io.Copy(io.MultiWriter(writeTo(o.Stderr), ringSink(o.Ring, 'e')), rf)
		rf.Close()
	}()
	go func() {
		<-done
		// 冲刷宽限后收尾（管道路线泵随 EOF 自退，PumpsDone 仅为契约一致）
		pumpsDone <- struct{}{}
	}()

	h := &ChildHandle{Pid: int(pi.ProcessId), PumpsDone: pumpsDone}
	h.Wait = func() int { <-done; return exitCode }
	h.Signal = func(sig os.Signal) { windows.TerminateProcess(pi.Process, 130) }
	h.KillGroup = func() { windows.TerminateProcess(pi.Process, 130) }
	h.CloseInput = func() { inRW.Close() }
	return h, nil
}

func writeTo(f *os.File) io.Writer {
	if f == nil {
		return io.Discard
	}
	return f
}

func ringSink(r *Ring, ch byte) io.Writer {
	if r == nil {
		return io.Discard
	}
	return ringWriter{r: r, ch: ch}
}

type ringWriter struct {
	r  *Ring
	ch byte
}

func (w ringWriter) Write(p []byte) (int, error) {
	w.r.TryEnqueue(w.ch, string(p))
	return len(p), nil
}
