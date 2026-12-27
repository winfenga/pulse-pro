// pulsecast：Pulse Cast 单二进制（SRS K.2/K.7）——pulse-run / pulse-tee / pulse-sink
// 三入口共用（argv0 分派 + 子命令 run/tee/sink 双形态；打包别名 pcast/ptee 见 packaging）。
//
//	pulse-run [--tag NAME] [--node ID] -- <原命令> [参数...]   （推荐入口）
//	<原命令> 2>&1 | pulse-tee [-a 日志文件]                    （tee 替身，-a 追加语义）
//	<原命令> > >(pulse-sink) 2> >(pulse-sink --stderr)          （进程替换旁路）
//	pulsecast tty                                               （isatty 探针，验收 E）
//	pulsecast parse                                              （K.5 解析器自检，验收 C/D）
//
// 配置：cast.toml（~/.config/pulse/cast.toml 与 %APPDATA%\Pulse\cast.toml，K.7）
// 字段优先级：命令行 flag > 环境变量 PULSE_CAST_* > cast.toml > 默认（K.4）。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"pulsepro/internal/cast"
)

var version = "dev"

func main() {
	argv0 := strings.ToLower(filepath.Base(os.Args[0]))
	args := os.Args[1:]
	mode := ""
	switch argv0 {
	case "pulse-run", "pcast":
		mode = "run"
	case "pulse-tee", "ptee":
		mode = "tee"
	case "pulse-sink":
		mode = "sink"
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "run", "tee", "sink", "tty", "parse", "version":
			mode = args[0]
			args = args[1:]
		}
	}
	if mode == "" {
		mode = "run" // K.2 推荐入口默认
	}
	switch mode {
	case "run":
		runMode(args)
	case "tee":
		teeMode(args)
	case "sink":
		sinkMode(args)
	case "tty":
		ttyMode()
	case "parse":
		parseMode(args)
	case "version":
		fmt.Println("pulsecast", version, runtime.GOOS+"/"+runtime.GOARCH)
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `pulsecast — Pulse Cast 输出投影（SRS K）
  pulse-run [--tag N] [--node ID] -- <cmd> [args...]   替换入口（PTY/ConPTY 承接）
  pulse-tee [-a file]                                  tee 替身（-a 追加/创建语义）
  pulse-sink [--stderr]                                进程替换旁路
  pulsecast tty | parse | version                      探针/解析自检
  -- 分隔符强制（K.2）；cast.toml 见 `+cast.ConfigPath())
}

// ── 公共配置（flag > env > cast.toml > 默认） ──────────────────────

type castOpts struct {
	tag      string
	nodeID   string
	url      string
	token    string
	queueMB  int
	queueLn  int
	drop     string
	rateBps  int
	stalledS int
	noCast   bool
	cfg      cast.Config
}

func loadCastOpts(fs *flag.FlagSet) *castOpts {
	cfg := cast.LoadConfig()
	o := &castOpts{
		tag: cfg.Tag, nodeID: cfg.NodeID, url: cfg.URL, token: cfg.Token,
		queueMB: cfg.QueueMB, queueLn: cfg.QueueLines, drop: cfg.Drop,
		rateBps: cfg.RateBps, stalledS: cfg.StalledS,
	}
	fs.StringVar(&o.tag, "tag", o.tag, "任务名（界面区分并行任务，K.8）")
	fs.StringVar(&o.nodeID, "node", o.nodeID, "节点 ID（默认主机名）")
	fs.StringVar(&o.url, "url", o.url, "pulsed 服务地址（cast.toml [cast] url）")
	fs.StringVar(&o.token, "token", o.token, "pulsed Token")
	fs.IntVar(&o.queueMB, "queue-mb", o.queueMB, "有界队列上限 MiB（K.4 默认 1）")
	fs.IntVar(&o.queueLn, "queue-lines", o.queueLn, "有界队列上限行数（K.4 默认 4096）")
	fs.StringVar(&o.drop, "drop", o.drop, "丢弃策略 newest|oldest（K.4 默认 newest）")
	fs.IntVar(&o.rateBps, "rate", o.rateBps, "投影限速 字节/秒（0=不限；验收 B 用 1024）")
	fs.IntVar(&o.stalledS, "stalled-s", o.stalledS, "stalled 阈值秒（K.5 默认 120）")
	fs.BoolVar(&o.noCast, "no-cast", false, "不投影（等价性对照用）")
	// env 覆盖（PULSE_CAST_URL 等）
	if v := os.Getenv("PULSE_CAST_URL"); v != "" {
		o.url = v
	}
	if v := os.Getenv("PULSE_CAST_TOKEN"); v != "" {
		o.token = v
	}
	if v := os.Getenv("PULSE_CAST_TAG"); v != "" {
		o.tag = v
	}
	if v := os.Getenv("PULSE_CAST_RATE"); v != "" {
		fmt.Sscanf(v, "%d", &o.rateBps)
	}
	return o
}

func (o *castOpts) newMeta(mode string, cmdArgs []string) *cast.CastMeta {
	cmd := strings.Join(cmdArgs, " ")
	return &cast.CastMeta{
		CastID:    cast.NewCastID(),
		Tag:       o.tag,
		Cmd:       cast.MaskCmd(cmd, o.cfg),
		CmdRawLen: len(cmd),
		PID:       os.Getpid(),
		Platform:  runtime.GOOS,
		NodeID:    o.nodeID,
		StartedAt: time.Now().UnixMilli(),
		QueueMB:   o.queueMB,
		QueueLn:   o.queueLn,
		Drop:      o.drop,
		Mode:      mode,
	}
}

func (o *castOpts) newRing() *cast.Ring {
	oldest := o.drop == "oldest"
	return cast.NewRing(o.queueLn, int64(o.queueMB)<<20, oldest)
}

func (o *castOpts) sender(meta *cast.CastMeta, ring *cast.Ring) *cast.Sender {
	return &cast.Sender{URL: o.url, Token: o.token, CastID: meta.CastID,
		Ring: ring, RateBps: o.rateBps, HTTP: cast.DefaultHTTP, Meta: meta}
}

// ── run：pulse-run（替换入口） ─────────────────────────────────────

func runMode(args []string) {
	fs := flag.NewFlagSet("pulse-run", flag.ContinueOnError)
	o := loadCastOpts(fs)
	fs.Usage = usage
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	cmdArgs := fs.Args()
	// K.2：-- 分隔符强制（避免被包装命令的 flag 误解析成 wrapper 自身参数）
	hasDD := false
	for _, a := range os.Args[1:] {
		if a == "--" {
			hasDD = true
			break
		}
	}
	if len(cmdArgs) == 0 {
		fmt.Fprintln(os.Stderr, "pulse-run: 缺少被包装命令（K.2：pulse-run [--tag N] -- <cmd> [args...]）")
		os.Exit(2)
	}
	if !hasDD {
		fmt.Fprintln(os.Stderr, "pulse-run: -- 分隔符强制（K.2）：pulse-run -- tag 值 -- <cmd> ...")
		os.Exit(2)
	}
	meta := o.newMeta("run", cmdArgs)
	ring := o.newRing()
	snd := o.sender(meta, ring)
	if !o.noCast {
		snd.Hello(meta)
	}

	h, err := cast.Spawn(&cast.SpawnOpts{Args: cmdArgs,
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Ring: ring, Mode: "run"})
	if err != nil {
		fmt.Fprintf(os.Stderr, "pulse-run: spawn: %v\n", err)
		os.Exit(1)
	}
	done := make(chan struct{})
	sndDone := make(chan struct{})
	go func() {
		if !o.noCast {
			snd.Run(done)
		}
		close(sndDone)
	}()

	code := h.Wait()
	// 泵排空（Windows ConPTY 冲刷竞态：子进程先退，conhost 输出可能未落管）≤2s
	if h.PumpsDone != nil {
		select {
		case <-h.PumpsDone:
		case <-time.After(2 * time.Second):
		}
	}
	close(done) // 关写端 → sender 冲剩余帧（K.4 coproc 教训：tee 收 EOF）
	<-sndDone
	if !o.noCast {
		snd.PostEnd(code)
	}
	// 兜底：子进程组已收尸（Wait）；信号路径残留则补 kill（K.3 不遗留孤儿）
	h.KillGroup()
	os.Exit(code)
}

// ── tee：pulse-tee（tee 替身，K.2） ────────────────────────────────

func teeMode(args []string) {
	fs := flag.NewFlagSet("pulse-tee", flag.ContinueOnError)
	o := loadCastOpts(fs)
	appendLog := fs.String("a", "", "日志文件（追加/创建语义与 tee 一致；空 = 仅投影）")
	fs.Usage = usage
	fs.Parse(args)

	meta := o.newMeta("tee", []string{"pulse-tee"})
	ring := o.newRing()
	snd := o.sender(meta, ring)
	snd.Hello(meta)

	var f *os.File
	if *appendLog != "" {
		f, err := os.OpenFile(*appendLog,
			os.O_CREATE|os.O_WRONLY|flagAppend(*appendLog), 0o644)
		if err != nil {
			// K.3 文件重定向：日志写入失败按策略告警但不阻断主流程
			fmt.Fprintf(os.Stderr, "pulse-tee: 日志文件告警（不阻断）：%v\n", err)
		} else {
			defer f.Close()
		}
	}
	buf := make([]byte, 8192)
	for {
		n, err := os.Stdin.Read(buf)
		if n > 0 {
			if f != nil {
				f.Write(buf[:n])
			}
			os.Stdout.Write(buf[:n]) // tee 语义：同时写 stdout
			ring.TryEnqueue('o', string(buf[:n]))
		}
		if err != nil {
			break // EOF：上游命令退出关写端（K.4）
		}
	}
	if f != nil {
		f.Sync()
	}
	sndDone := make(chan struct{})
	go func() { snd.Run(closedChan()); close(sndDone) }()
	<-sndDone
	snd.PostEnd(0) // tee 退出码 = 0（管道形态真实码走 PIPESTATUS，K.3）
}

func flagAppend(path string) int {
	if _, err := os.Stat(path); err == nil {
		return os.O_APPEND // -a 追加语义与 tee 一致
	}
	return 0 // 创建
}

// ── sink：pulse-sink（进程替换旁路，K.2 进阶入口） ─────────────────

func sinkMode(args []string) {
	fs := flag.NewFlagSet("pulse-sink", flag.ContinueOnError)
	o := loadCastOpts(fs)
	byStderr := fs.Bool("stderr", false, "通道标为 stderr")
	fs.Usage = usage
	fs.Parse(args)
	ch := byte('o')
	if *byStderr {
		ch = 'e'
	}
	meta := o.newMeta("sink", []string{"pulse-sink"})
	ring := o.newRing()
	snd := o.sender(meta, ring)
	snd.Hello(meta)
	buf := make([]byte, 8192)
	for {
		n, err := os.Stdin.Read(buf)
		if n > 0 {
			ring.TryEnqueue(ch, string(buf[:n])) // 只投影，不写 stdout（旁路）
		}
		if err != nil {
			break
		}
	}
	snd.Run(closedChan())
	snd.PostEnd(0)
}

func closedChan() chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}

// ── tty：isatty 探针（验收 E：isatty 保持） ────────────────────────

func ttyMode() {
	fmt.Printf("platform=%s isatty stdout=%v stdin=%v stderr=%v\n",
		runtime.GOOS, isatty(os.Stdout), isatty(os.Stdin), isatty(os.Stderr))
}

// ── parse：K.5 解析器自检（验收 C/D 证据面） ───────────────────────

func parseMode(args []string) {
	fs := flag.NewFlagSet("parse", flag.ContinueOnError)
	stalledS := fs.Int("stalled-s", 0, "N 秒无新字节 → stalled 提示（0=关）")
	cmdHint := fs.String("cmd", "", "命令串（python -u 缓冲提示检查）")
	fs.Parse(args)
	if h := cast.BufferHint(*cmdHint); h != "" {
		fmt.Println(jsonLine(map[string]any{"bufferHint": h}))
	}
	last := cast.CastProgress{Kind: "none"}
	var lines int64
	var lastTS int64 = time.Now().UnixMilli()
	startTS := lastTS
	dec := json.NewDecoder(os.Stdin)
	var raw string
	for dec.More() {
		if err := dec.Decode(&raw); err == io.EOF {
			break
		} else if err != nil {
			break
		}
		lines++
		lastTS = time.Now().UnixMilli()
		p, ok := cast.ParseFrame(raw)
		if ok {
			last = p
			last.TS = lastTS
			fmt.Println(jsonLine(map[string]any{"line": truncate(raw, 120), "progress": p}))
		}
	}
	hb := cast.CastProgress{Kind: "heartbeat", Quality: "heartbeat",
		HeartLines: lines, LastLine: truncate(raw, 120), TS: time.Now().UnixMilli()}
	if lastTS > startTS {
		hb.HeartRate = float64(lines) * 1000 / float64(lastTS-startTS)
	}
	fmt.Println(jsonLine(map[string]any{"summary": map[string]any{
		"lines": lines, "lastProgress": last, "heartbeat": hb,
		"stalledS": *stalledS, "idleMs": time.Now().UnixMilli() - lastTS,
	}}))
}

func jsonLine(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
