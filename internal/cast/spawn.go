// spawn.go：子进程承接（K.7 双平台）。
// Linux：openpty 承接 stdout（isatty 保持，tqdm 等不关进度条）；stderr 独立通道（pipe，
//
//	不自动并入 stdout，K.3）；stdin 原 fd 透传（EOF 语义/ isatty 与原命令一致）。
//
// Windows：ConPTY（CreatePseudoConsole）持有会话，一端写回真实控制台、一端入队；
//
//	明确不用 AttachConsole 作主路线（被 attach 宿主在目标窗口关闭/Ctrl+C 时连带终止）。
//
// 信号：SIGINT/TERM/HUP 转发到子进程组（Linux kill(-pgid)；Windows CTRL_C_EVENT 转发）；
// wrapper 退出不遗留孤儿（Wait 收尸 + 兜底 kill/TerminateProcess）。
// 环境：继承 cwd/env/umask/pgrp/rlimit（exec 默认继承；Setsid 换进程组以承接 ctty，K.3 信号条为准）。
package cast

import (
	"os"
	"runtime"
	"syscall"
)

// SpawnOpts 承接参数。Stdin/Stdout/Stderr = 原目标（透传写回处）。
type SpawnOpts struct {
	Args   []string
	Stdin  *os.File
	Stdout *os.File
	Stderr *os.File
	Ring   *Ring
	Mode   string // run | tee | sink（tee/sink 不 spawn 子进程，由 main 处理）
}

// ChildHandle 子进程句柄：Wait 阻塞至退出并返回透传退出码；Signal 转发；KillGroup 兜底。
type ChildHandle struct {
	Pid        int
	Wait       func() int
	Signal     func(sig os.Signal)
	KillGroup  func()
	CloseInput func()        // 命令退出时关写端，让 tee/投影收 EOF（K.4 coproc 教训）
	PumpsDone  chan struct{} // 输出泵退出信号（ConPTY 冲刷竞态：Wait 先返回，泵可能仍在写）
}

// Spawn 平台分派。
func Spawn(o *SpawnOpts) (*ChildHandle, error) {
	if runtime.GOOS == "windows" {
		return spawnPlatform(o)
	}
	return spawnPlatform(o)
}

// exitCodeOf 退出码透传（K.3）：正常退出取 ExitCode；信号退出取 128+signum（与 bash 一致）。
func exitCodeOf(ps *os.ProcessState) int {
	if ps == nil {
		return 0
	}
	if c := ps.ExitCode(); c >= 0 {
		return c
	}
	if s, ok := ps.Sys().(syscall.WaitStatus); ok && s.Signaled() {
		return 128 + int(s.Signal())
	}
	return 0
}
