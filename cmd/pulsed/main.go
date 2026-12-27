// pulsed：Pulse Pro 守护进程（SRS 2.4 / 6 / E.4）。
// 单二进制：采集循环 + 时序存储 + HTTP/WebSocket 服务 + 内嵌 Web 前端。
// 三形态（E.4）：前台（默认）/ 托盘（-tray，SRS 2.8 常驻迷你曲线）/ Windows 服务（-service）。
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"pulsepro/internal/alerts"
	"pulsepro/internal/casts"
	"pulsepro/internal/cluster"
	"pulsepro/internal/model"
	"pulsepro/internal/provider"
	"pulsepro/internal/server"
)

// dbgMain 压实等低频日志（-debug 打开）。
func dbgMain(format string, v ...any) {
	if debugFlag {
		log.Printf(format, v...)
	}
}

var debugFlag bool

// version 构建期注入：-ldflags "-X main.version=v1.0.0"（Makefile / Dockerfile 用）。
var version = "dev"

// options 全量命令行选项（main 解析；runMain 消费；service 形态复用同一套）。
type options struct {
	addr         string
	provName     string
	tok          string
	interval     int
	nodeID       string
	dataDir      string
	debug        bool
	historyOn    bool
	alertsFile   string
	compactMin   int
	peerURL      string
	peerToken    string
	mdnsOn       bool
	mdnsEvery    int
	recordOn     bool
	sessionPath  string
	sessKeepDays int
	sessMaxKeep  int
	noAdapt      bool
	serviceMode  bool
	trayMode     bool
	shellMode    bool
	shellURL     string
	shellTmplID  string
	shellEngine  string
	shellDemo    bool
	castKeepDays int
	castStalled  int
	agentTok     string // M13：agent 专用凭证（-agent-token；空 = 与主 token 同）
}

func parseOptions() *options {
	addr := flag.String("addr", "0.0.0.0:8420", "监听地址（2.4：默认 0.0.0.0:8420）")
	provName := flag.String("provider", "auto", "auto | windows | linux | mock | replay")
	tok := flag.String("token", "", "访问 Token（默认随机生成并打印）")
	interval := flag.Int("interval", 1000, "采集间隔 ms（100ms 高频可开关，5 章）")
	nodeID := flag.String("node", "", "节点 ID（默认主机名）")
	dataDir := flag.String("data", "", "数据目录（默认 ~/.local/share/pulse）")
	debug := flag.Bool("debug", false, "调试日志（WS 帧/发送/ack + tick 分拍计时 + 环/堆统计，§6.1 / M8 N2）")
	historyOn := flag.Bool("history", true, "落盘时序库与自动降采样（M2 / 2.7；关闭则只用内存环）")
	alertsFile := flag.String("alerts", "", "告警规则 JSON（数组；同 key+op+level 覆盖内置，其余追加，2.3）")
	compactMin := flag.Int("compact-every", 5, "落盘库压实周期（分钟）")
	peerURL := flag.String("peer", "", "汇总节点地址（M5 push：把本节点快照 POST 到 <peer>/api/v1/ingest）")
	peerToken := flag.String("peer-token", "", "汇总节点 Token（默认同 -token）")
	mdnsOn := flag.Bool("mdns", true, "mDNS 发现同网段 pulsed（_pulse._tcp.local，2.6；尽力而为）")
	mdnsEvery := flag.Int("mdns-every", 30, "mDNS 重查询间隔（秒）")
	recordOn := flag.Bool("record", true, "会话录制（M6 / G.1 /api/v1/sessions；关则不写 sessions/）")
	sessionPath := flag.String("session", "", "replay provider 的会话文件（-provider replay 用；默认取最新）")
	sessKeepDays := flag.Int("session-keep-days", 7, "会话保留天数（§6.15③；≤0 = 不按天过期）")
	sessMaxKeep := flag.Int("session-max", 0, "会话数上限：只保留最新 N 个归档（0 = 不限）")
	noAdapt := flag.Bool("no-adapt", false, "关闭自动降级（SRS 5 章：低资源时自动降级采集频率；默认开）")
	serviceMode := flag.Bool("service", false, "Windows 服务形态（E.4：sc create PulsePro binPath=... -service）")
	trayMode := flag.Bool("tray", false, "系统托盘 + 迷你曲线（SRS 2.8 / E.4；Windows）")
	// M10 本地壳（SRS I.9 / H.6 / I.8）
	shellMode := flag.Bool("shell", false, "本地壳多视图模式（M10 / I.9：原生窗口承载 embed Web UI；Windows WebView2 / Linux WebKitGTK；引擎缺失如实降级 H.6）")
	shellURL := flag.String("shell-url", "", "壳目标地址（默认本实例 http://localhost:<port>/?token=…；探针可指已有实例，如 :846x）")
	shellTmpl := flag.String("shell-template", "monitor-wall", "初始工作区模板（monitor-wall|duty-wall|home-lab|bigscreen；I.9 四模板）")
	shellEngine := flag.String("shell-engine", "auto", "壳引擎：auto|webview|browser（browser = 如实降级默认浏览器，H.6 口径）")
	shellDemo := flag.Bool("shell-demo", false, "每 8s 循环切换模板 + 双向 postMessage 证据日志（M10 验证）")
	castKeepDays := flag.Int("cast-keep-days", 7, "cast 会话留存天数（K.6 留存期与自动清理；≤0 不按天）")
	castStalled := flag.Int("cast-stalled", 120, "cast stalled 阈值秒（K.5：无新字节且进程仍在 → 提示级告警，不杀进程）")
	agentTok := flag.String("agent-token", "", "M13：agent 专用凭证（/api/v1/agent/snapshot?agent_token= 与主 token 并列；pulsed agent CLI 默认用它）")
	flag.Parse()
	debugFlag = *debug // M8 N2 修：原在 Parse 前赋值，恒为默认 false（-debug 对 main 侧日志从未生效）

	o := &options{
		addr: *addr, provName: *provName, tok: *tok, interval: *interval, nodeID: *nodeID,
		dataDir: *dataDir, debug: *debug, historyOn: *historyOn, alertsFile: *alertsFile,
		compactMin: *compactMin, peerURL: *peerURL, peerToken: *peerToken, mdnsOn: *mdnsOn,
		mdnsEvery: *mdnsEvery, recordOn: *recordOn, sessionPath: *sessionPath,
		sessKeepDays: *sessKeepDays, sessMaxKeep: *sessMaxKeep, noAdapt: *noAdapt,
		serviceMode: *serviceMode, trayMode: *trayMode,
		shellMode: *shellMode, shellURL: *shellURL, shellTmplID: *shellTmpl,
		shellEngine: *shellEngine, shellDemo: *shellDemo,
		castKeepDays: *castKeepDays, castStalled: *castStalled,
		agentTok: *agentTok,
	}
	if o.nodeID == "" {
		hn, err := os.Hostname()
		if err == nil {
			o.nodeID = hn
		} else {
			o.nodeID = "pulse-node"
		}
	}
	if o.dataDir == "" {
		home, _ := os.UserHomeDir()
		o.dataDir = filepath.Join(home, ".local", "share", "pulse")
	}
	os.MkdirAll(o.dataDir, 0o755)
	if o.tok == "" {
		b := make([]byte, 8)
		rand.Read(b)
		o.tok = hex.EncodeToString(b)
	}
	return o
}

func main() {
	// 2.8 CLI：pulse top / pulse why（pulsed 子命令；打包别名 pulse 见 packaging/）。
	// 无桌面/无 TTY 环境正常工作（验收 H）。
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "top":
			cliTop(append([]string{os.Args[0]}, os.Args[2:]...))
			return
		case "why":
			cliWhy(append([]string{os.Args[0]}, os.Args[2:]...))
			return
		case "agent": // M13 L.2：agent CLI（无桌面取快照/audit）；argv 不带程序名（自写扫描器口径）
			cliAgent(os.Args[2:])
			return
		}
	}
	o := parseOptions()
	svcLogPath = filepath.Join(o.dataDir, "pulse-svc.log")
	svcLog("main enter serviceMode=%v args=%v", o.serviceMode, os.Args)
	if o.serviceMode {
		isSvc, err := svcRun(o)
		svcLog("svcRun isSvc=%v err=%v", isSvc, err)
		if err != nil {
			log.Fatal(err)
		}
		if !isSvc {
			log.Println("-service：未在 SCM 下 → 前台形态继续")
			runMain(o, nil)
			return
		}
		return
	}
	runMain(o, nil)
}

// svcLog 服务形态无控制台 → 文件日志（%TEMP%\pulse-svc.log，M8 服务调试证据面）。
// 放 main.go：跨平台编译，非 Windows 形态也写（/tmp/pulse-svc.log），排障统一。
// svcLogPath：main 设为 <dataDir>/pulse-svc.log（服务以 LocalSystem 跑，os.TempDir 不可靠，
// 数据目录必然存在且可写；M8 实测 C:\Windows\Temp 写不进）。
var svcLogPath string

func svcLog(format string, v ...any) {
	p := svcLogPath
	if p == "" {
		p = filepath.Join(os.TempDir(), "pulse-svc.log")
	}
	f, err := os.OpenFile(p,
		os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "[%s] "+format+"\n", append([]any{time.Now().Format("15:04:05")}, v...)...)
}

// runMain 采集循环 + 存储 + 服务 + 托盘（三形态共用；extStop 为服务停止信号）。
func runMain(o *options, extStop <-chan struct{}) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if extStop != nil {
		go func() {
			select {
			case <-extStop:
				cancel()
			case <-ctx.Done():
			}
		}()
	}

	if o.provName == "replay" && o.sessionPath == "" {
		o.sessionPath = provider.LatestSessionFile(filepath.Join(o.dataDir, "sessions"))
	}
	prov, err := provider.New(o.provName, provider.Config{NodeID: o.nodeID, IntervalMs: o.interval,
		SessionPath: o.sessionPath, Debug: o.debug})
	if err != nil {
		log.Fatal(err)
	}
	if err := prov.Start(ctx); err != nil {
		log.Fatal(err)
	}
	defer prov.Stop()

	store := model.NewStore()
	hub := server.NewHub()
	// M2：落盘时序库（NDJSON 分片 + 自动降采样）与告警引擎
	var tdb *model.TDB
	if o.historyOn {
		t, err := model.NewTDB(o.dataDir)
		if err != nil {
			log.Printf("history db: %v（继续，仅用内存环）", err)
		} else {
			tdb = t
			tdb.SetSelfNode(o.nodeID) // §6.14④：node="" 过滤匹配本机
		}
	}
	rules := alerts.DefaultRules()
	if o.alertsFile != "" {
		extra, err := alerts.ParseRules(o.alertsFile)
		if err != nil {
			log.Printf("alerts rules: %v", err)
		} else {
			rules = alerts.Merge(rules, extra)
		}
	}
	engine := alerts.New(rules, o.dataDir)
	agg := cluster.NewAggregator(o.nodeID, o.tok, hub)
	if tdb != nil {
		agg.SetTDB(tdb) // §6.14④：多机汇集样本与落盘库打通
	}
	var rec *model.Sessions
	if o.recordOn {
		r, err := model.NewSessions(filepath.Join(o.dataDir, "sessions"), o.nodeID, prov.Platform(), int64(o.interval),
			o.sessKeepDays, o.sessMaxKeep)
		if err != nil {
			log.Printf("sessions: %v（继续，不录制）", err)
		} else {
			rec = r
		}
	}
	// M11/M12：Pulse Cast 会话存储（K.6）+ stalled 巡检（K.5）+ 留存期清理（K.6）
	castStore := casts.New(filepath.Join(o.dataDir, "casts"), o.castKeepDays, o.castStalled, hub.Broadcast)
	castStore.SetProcInfo(func(pid int) (float64, int64, bool) {
		for _, p := range store.Processes() {
			if p.PID == pid {
				return p.CPUUtilPct, p.MemRSSBytes, true
			}
		}
		return 0, 0, false
	})
	srv := server.New(prov, store, hub, o.tok, o.nodeID, o.dataDir, tdb, engine, agg, rec, castStore)
	server.SetDebug(o.debug)
	srv.SetAgentToken(o.agentTok) // M13：agent 专用凭证（空 = 回落主 token 鉴权）

	// M8 托盘（SRS 2.8：托盘常驻迷你曲线）：Windows 实装，其余平台如实跳过
	if o.trayMode {
		if traySupported() {
			go startTray(store, fmt.Sprintf("http://localhost:%s/?token=%s", portOf(o.addr), o.tok), cancel)
		} else {
			log.Printf("tray: %s 不支持托盘（跳过）", runtime.GOOS)
		}
	}

	// 采集循环：Collect + Processes + ProcessSamples -> Store(发号) -> Hub 广播。
	// 顺序固定：ProcessSamples（linux 侧）依赖 Processes 的最近一次结果。
	tick := func() {
		var ph [8]time.Duration // M8 N2：分拍计时（-debug 打开才打）
		markT := time.Now()
		mark := func(i int) { ph[i] = time.Since(markT); markT = time.Now() }
		samples, err := prov.Collect(ctx)
		if err != nil {
			log.Printf("collect: %v", err)
		}
		mark(0)
		var procs []model.ProcessInfo
		if ps, err := prov.Processes(ctx); err == nil {
			procs = ps
			store.SetProcesses(ps)
		}
		mark(1)
		if ps, err := prov.ProcessSamples(ctx); err == nil {
			samples = append(samples, ps...)
		}
		mark(2)
		assigned := store.Push(samples)
		mark(3)
		hub.BroadcastSamples(assigned)
		mark(4)
		if tdb != nil {
			tdb.Append(assigned)
		}
		mark(5)
		if rec != nil {
			var ac *int
			if engine != nil {
				c := len(engine.Active())
				ac = &c
			}
			rec.Append(assigned, procs, ac)
		}
		mark(6)
		if engine != nil {
			if evs := engine.Evaluate(store); len(evs) > 0 {
				// G.1 alert 帧：{type:"alert", alerts:[...]}（active/cleared 都走这条）
				hub.Broadcast(map[string]any{"type": "alert", "ts": time.Now().UnixMilli(), "alerts": evs})
				engine.Flush(o.dataDir)
			}
		}
		mark(7)
		if debugFlag {
			log.Printf("tick: collect=%v procs=%v psamples=%v push=%v bcast=%v tdb=%v rec=%v alerts=%v",
				ph[0], ph[1], ph[2], ph[3], ph[4], ph[5], ph[6], ph[7])
		}
	}
	tick() // 先采一拍，Web 首屏即有数据
	go func() {
		// M8 N2 / SRS 5 章：低资源自动降级采集频率（默认开，-no-adapt 关）：
		// tick 耗时 EMA > 60% 间隔 → 间隔 ×2（上限 ×5）；< 20% → 逐级恢复。
		base := time.Duration(o.interval) * time.Millisecond
		eff := base
		var emaMs float64
		t := time.NewTicker(eff)
		defer t.Stop()
		var ticks int
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				// M9 control set_interval（G.1）：设的是自适应「基线」（0=未设置 → 默认 -interval）。
				// 基线变更即重置 eff，降级/恢复逻辑围绕新基线运行（否则 N2 自适应会把手动值拉回默认）。
				if d := srv.DesiredIntervalMs(); d > 0 {
					if wb := time.Duration(d) * time.Millisecond; wb != base {
						base = wb
						eff = wb
						t.Reset(eff)
						dbgMain("interval baseline -> %s (control)", eff)
					}
				}
				t0 := time.Now()
				tick()
				emaMs = emaMs*0.7 + float64(time.Since(t0).Microseconds())/1000*0.3
				ticks++
				if debugFlag && ticks%60 == 0 {
					st := store.Stats()
					var ms runtime.MemStats
					runtime.ReadMemStats(&ms)
					log.Printf("stats: rings=%d procRings=%d pts=%d/%d | tick ema=%.0fms eff=%s | heap=%dMB",
						st.Rings, st.ProcRings, st.RingPoints, st.ProcPoints, emaMs, eff, ms.HeapAlloc>>20)
				}
				if o.noAdapt {
					continue
				}
				if emaMs > 0.6*float64(base.Milliseconds()) && eff*2 <= base*5 {
					eff *= 2
					t.Reset(eff)
					dbgMain("adapt: degrade interval -> %s (tick ema %.0fms)", eff, emaMs)
				} else if emaMs < 0.2*float64(base.Milliseconds()) && eff > base {
					eff /= 2
					if eff < base {
						eff = base
					}
					t.Reset(eff)
					dbgMain("adapt: recover interval -> %s", eff)
				}
			}
		}
	}()
	// 落盘库压实（M2：原始小时片 -> 5 分钟聚合片，并按保留期清理）
	if tdb != nil {
		go func() {
			t := time.NewTicker(time.Duration(o.compactMin) * time.Minute)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					n, rm := tdb.Compact(time.Now())
					dbgMain("history compact: agg=%d removed=%d", n, rm)
				}
			}
		}()
	}
	// 会话保留期清理（§6.15③）：启动一次 + 每小时
	if rec != nil {
		if n := rec.Prune(time.Now()); n > 0 {
			dbgMain("sessions prune: removed=%d", n)
		}
		go func() {
			t := time.NewTicker(time.Hour)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if n := rec.Prune(time.Now()); n > 0 {
						dbgMain("sessions prune: removed=%d", n)
					}
				}
			}
		}()
	}
	// cast stalled 巡检（5s）+ 留存期清理（每小时）（K.5/K.6）
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				castStore.StalledTick()
			}
		}
	}()
	go func() {
		if n := castStore.Prune(time.Now()); n > 0 {
			dbgMain("casts prune: removed=%d", n)
		}
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if n := castStore.Prune(time.Now()); n > 0 {
					dbgMain("casts prune: removed=%d", n)
				}
			}
		}
	}()
	// M5：多机汇集——pull/mdns 节点轮询 + 本节点作为推送方
	doneCh := make(chan struct{})
	go agg.PollLoop(doneCh, 5*time.Second)
	if o.peerURL != "" {
		pt := o.peerToken
		if pt == "" {
			pt = o.tok
		}
		go cluster.PushLoop(o.peerURL, pt, o.nodeID, time.Duration(o.interval)*time.Millisecond,
			func() ([]model.Sample, []model.ProcessInfo, []model.Sample, *int) {
				samples, _ := prov.Collect(ctx)
				procs, _ := prov.Processes(ctx)
				ps, _ := prov.ProcessSamples(ctx)
				var al *int
				if engine != nil {
					c := len(engine.Active())
					al = &c
				}
				return samples, procs, ps, al
			})
	}
	if o.mdnsOn {
		browse := cluster.NewMDNSBrowse(o.nodeID, prov.Platform(), portInt(o.addr))
		go browse.Run(doneCh, time.Duration(o.mdnsEvery)*time.Second)
		go func() {
			t := time.NewTicker(10 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-doneCh:
					return
				case <-t.C:
					for _, p := range browse.Peers() {
						agg.UpsertManual(p.NodeID, fmt.Sprintf("http://%s:%d", p.Host, p.Port), "mdns", "")
					}
				}
			}
		}()
	}
	defer close(doneCh)

	httpSrv := &http.Server{Addr: o.addr, Handler: srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		// 5s 上限：保活连接挂着时 Shutdown 不致拖住服务停止（M8 实测 stop 路径）。
		shCtx, shCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shCancel()
		httpSrv.Shutdown(shCtx)
	}()

	caps := srv.CapabilitiesSummary()
	ln, err := net.Listen("tcp", o.addr)
	if err != nil {
		log.Fatal(err)
	}
	lanIP := lanAddress()
	fmt.Println("──────────────────────────────────────────────")
	fmt.Println(" Pulse Pro · pulsed")
	fmt.Printf("  version    : %s\n", version)
	fmt.Printf("  provider   : %s (%s)\n", prov.Name(), prov.Platform())
	fmt.Printf("  node       : %s\n", o.nodeID)
	fmt.Printf("  kernel     : %s\n", caps.Kernel)
	fmt.Printf("  caps       : supported=%d partial=%d unsupported=%d\n", caps.Supported, caps.Partial, caps.Unsupported)
	fmt.Printf("  data dir   : %s\n", o.dataDir)
	fmt.Printf("  local      : http://localhost:%s/?token=%s\n", portOf(o.addr), o.tok)
	if lanIP != "" {
		fmt.Printf("  lan        : http://%s:%s/?token=%s\n", lanIP, portOf(o.addr), o.tok)
	}
	fmt.Printf("  websocket  : ws://%s:%s/ws/v1/stream?token=%s\n", hostOf(o.addr), portOf(o.addr), o.tok)
	if o.peerURL != "" {
		fmt.Printf("  peer push  : %s\n", o.peerURL)
	}
	if o.mdnsOn {
		fmt.Printf("  mdns       : _pulse._tcp.local（每 %ds 重查询）\n", o.mdnsEvery)
	}
	if rec != nil {
		fmt.Printf("  sessions   : %s（/api/v1/sessions；保留 %dd / 上限 %d）\n",
			filepath.Join(o.dataDir, "sessions"), o.sessKeepDays, o.sessMaxKeep)
	}
	fmt.Printf("  casts      : %s（/api/v1/casts；保留 %dd / stalled %ds）\n",
		filepath.Join(o.dataDir, "casts"), o.castKeepDays, o.castStalled)
	if o.shellMode {
		fmt.Printf("  shell      : -shell 多视图（template=%s engine=%s demo=%v；I.9/H.6）\n",
			o.shellTmplID, o.shellEngine, o.shellDemo)
	}
	fmt.Println("──────────────────────────────────────────────")

	// M10 本地壳（SRS I.9 / H.6）：-shell —— 原生窗口承载 embed Web UI 多视图模式。
	// 窗口关闭 → cancel → 采集/服务整体退出（与 -tray 同口径）。
	if o.shellMode {
		base := o.shellURL
		if base == "" {
			base = fmt.Sprintf("http://localhost:%s/?token=%s", portOf(o.addr), o.tok)
		}
		if shellSupported() {
			go startShell(&shellConfig{base: base, tmplID: o.shellTmplID, engine: o.shellEngine,
				demo: o.shellDemo, dataDir: o.dataDir, exit: cancel})
		} else {
			log.Printf("shell: %s 无原生引擎 → H.6 降级（web/快照链路照旧）", runtime.GOOS)
		}
	}

	if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
	log.Println("pulsed stopped")
}

func portOf(addr string) string {
	if _, p, err := net.SplitHostPort(addr); err == nil {
		return p
	}
	return "8420"
}

func portInt(addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 8420
	}
	n, _ := strconv.Atoi(p)
	return n
}

func hostOf(addr string) string {
	_, h, err := net.SplitHostPort(addr)
	if err != nil || h == "" || h == "0.0.0.0" {
		return "localhost"
	}
	return h
}

// lanAddress 取第一个非回环 IPv4，便于打印局域网地址（2.4）。
func lanAddress() string {
	addrs, _ := net.InterfaceAddrs()
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && !ipnet.IP.IsLoopback() && ipnet.IP.To4() != nil {
			return ipnet.IP.String()
		}
	}
	return ""
}
