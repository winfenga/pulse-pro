//go:build linux

// pty_linux.go：Linux openpty 承接（K.7）。x/sys 无 Openpty 导出 → 原始 ioctl 实现：
// open /dev/ptmx → TIOCGPTN 取 pts 号 → TIOCSPTLCK 解锁 → open /dev/pts/N。
// 子进程 SysProcAttr{Setsid:true, Ctty:1}：新会话 + TIOCSCTTY(fd1=pty slave) →
// 子进程 stdout isatty=true（tqdm 进度条不关）；信号转发到子进程组（pgid=pid）。
package cast

import (
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func openPty() (master, slave *os.File, err error) {
	mfd, e := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, nil, e
	}
	var n uint32
	if _, _, e2 := unix.Syscall(unix.SYS_IOCTL, uintptr(mfd), unix.TIOCGPTN,
		uintptr(unsafe.Pointer(&n))); e2 != 0 {
		unix.Close(mfd)
		return nil, nil, e2
	}
	name := "/dev/pts/" + strconv.FormatUint(uint64(n), 10)
	var lock int32 // 0 = 解锁
	unix.Syscall(unix.SYS_IOCTL, uintptr(mfd), unix.TIOCSPTLCK, uintptr(unsafe.Pointer(&lock)))
	sfd, e3 := unix.Open(name, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if e3 != nil {
		unix.Close(mfd)
		return nil, nil, e3
	}
	return os.NewFile(uintptr(mfd), "cast-pty-master"), os.NewFile(uintptr(sfd), name), nil
}

func winsizeOf(f *os.File) unix.Winsize {
	var ws unix.Winsize
	if f != nil {
		if _, _, e := unix.Syscall(unix.SYS_IOCTL, f.Fd(), unix.TIOCGWINSZ,
			uintptr(unsafe.Pointer(&ws))); e == 0 && (ws.Row > 0 || ws.Col > 0) {
			return ws
		}
	}
	return unix.Winsize{Row: 24, Col: 80}
}

func spawnPlatform(o *SpawnOpts) (*ChildHandle, error) {
	master, slave, err := openPty()
	if err != nil {
		return nil, err
	}
	// 窗口尺寸同步（进度条宽度与原终端一致）
	ws := winsizeOf(o.Stdout)
	unix.Syscall(unix.SYS_IOCTL, master.Fd(), unix.TIOCSWINSZ, uintptr(unsafe.Pointer(&ws)))

	errR, errW, _ := os.Pipe() // stderr 独立通道（K.3：不自动并入 stdout）
	cmd := exec.Command(o.Args[0], o.Args[1:]...)
	cmd.Stdin = o.Stdin // 原 fd 透传：EOF 语义 / isatty 与原命令一致
	cmd.Stdout = slave  // pty slave = 子进程 fd 1（Ctty 指向它）
	cmd.Stderr = errW
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Ctty: 1}
	if err := cmd.Start(); err != nil {
		master.Close()
		slave.Close()
		errR.Close()
		errW.Close()
		return nil, err
	}
	errW.Close() // 父侧写端；子进程持有 dup
	pid := cmd.Process.Pid

	done := make(chan struct{})
	pumpsDone := make(chan struct{})
	var ps *os.ProcessState
	go func() {
		_ = cmd.Wait()
		ps = cmd.ProcessState
		close(done)
	}()
	// stdout 泵：master → 原目标 + ring('o')（主路径语义：写原目标 + 入队）
	go func() {
		buf := make([]byte, 8192)
		for {
			n, e := master.Read(buf)
			if n > 0 {
				if o.Stdout != nil {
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
		master.Close()
		close(pumpsDone)
	}()
	// stderr 泵：errR → 原 stderr + ring('e')
	go func() {
		buf := make([]byte, 8192)
		for {
			n, e := errR.Read(buf)
			if n > 0 {
				if o.Stderr != nil {
					o.Stderr.Write(buf[:n])
				}
				if o.Ring != nil {
					o.Ring.TryEnqueue('e', string(buf[:n]))
				}
			}
			if e != nil {
				break
			}
		}
		errR.Close()
	}()

	h := &ChildHandle{Pid: pid, PumpsDone: pumpsDone}
	h.Wait = func() int {
		<-done
		return exitCodeOf(ps)
	}
	h.Signal = func(sig os.Signal) {
		if s, ok := sig.(syscall.Signal); ok {
			unix.Kill(-pid, s) // 负 pgid = 子进程组（Setsid 后 pgid=pid）
		}
	}
	h.KillGroup = func() {
		unix.Kill(-pid, syscall.SIGKILL)
	}
	h.CloseInput = func() {} // stdin 透传：子进程直接读原 stdin，EOF 天然
	// 信号转发：SIGINT/TERM/HUP → 子进程组（K.3）
	go func() {
		ch := make(chan os.Signal, 4)
		signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
		for sig := range ch {
			h.Signal(sig)
		}
	}()
	return h, nil
}
