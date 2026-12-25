// pulsed：Pulse Pro 守护进程（SRS 2.4 / 6 / E.4）。
// 单二进制：采集循环 + 时序存储 + HTTP/WebSocket 服务 + 内嵌 Web 前端。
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

func main() {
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
	flag.Parse()
	debugFlag = *debug // M8 N2 修：原在 Parse 前赋值，恒为默认 false（-debug 对 main 侧日志从未生效）

	if *nodeID == "" {
		hn, err := os.Hostname()
		if err == nil {
			*nodeID = hn
		} else {
			*nodeID = "pulse-node"
		}
	}
	if *dataDir == "" {
		home, _ := os.UserHomeDir()
		*dataDir = filepath.Join(home, ".local", "share", "pulse")
	}
	os.MkdirAll(*dataDir, 0o755)

	if *tok == "" {
		b := make([]byte, 8)
		rand.Read(b)
		*tok = hex.EncodeToString(b)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if *provName == "replay" && *sessionPath == "" {
		*sessionPath = provider.LatestSessionFile(filepath.Join(*dataDir, "sessions"))
	}
	prov, err := provider.New(*provName, provider.Config{NodeID: *nodeID, IntervalMs: *interval,
		SessionPath: *sessionPath, Debug: *debug})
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
	if *historyOn {
		t, err := model.NewTDB(*dataDir)
		if err != nil {
			log.Printf("history db: %v（继续，仅用内存环）", err)
		} else {
			tdb = t
			tdb.SetSelfNode(*nodeID) // §6.14④：node="" 过滤匹配本机
		}
	}
	rules := alerts.DefaultRules()
	if *alertsFile != "" {
		extra, err := alerts.ParseRules(*alertsFile)
		if err != nil {
			log.Printf("alerts rules: %v", err)
		} else {
			rules = alerts.Merge(rules, extra)
		}
	}
	engine := alerts.New(rules, *dataDir)
	agg := cluster.NewAggregator(*nodeID, *tok, hub)
	if tdb != nil {
		agg.SetTDB(tdb) // §6.14④：多机汇集样本与落盘库打通
	}
	var rec *model.Sessions
	if *recordOn {
		r, err := model.NewSessions(filepath.Join(*dataDir, "sessions"), *nodeID, prov.Platform(), int64(*interval),
			*sessKeepDays, *sessMaxKeep)
		if err != nil {
			log.Printf("sessions: %v（继续，不录制）", err)
		} else {
			rec = r
		}
	}
	srv := server.New(prov, store, hub, *tok, *nodeID, *dataDir, tdb, engine, agg, rec)
	server.SetDebug(*debug)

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
				engine.Flush(*dataDir)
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
		base := time.Duration(*interval) * time.Millisecond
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
				if *noAdapt {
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
			t := time.NewTicker(time.Duration(*compactMin) * time.Minute)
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
	// M5：多机汇集——pull/mdns 节点轮询 + 本节点作为推送方
	doneCh := make(chan struct{})
	go agg.PollLoop(doneCh, 5*time.Second)
	if *peerURL != "" {
		pt := *peerToken
		if pt == "" {
			pt = *tok
		}
		go cluster.PushLoop(*peerURL, pt, *nodeID, time.Duration(*interval)*time.Millisecond,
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
	if *mdnsOn {
		browse := cluster.NewMDNSBrowse(*nodeID, prov.Platform(), portInt(*addr))
		go browse.Run(doneCh, time.Duration(*mdnsEvery)*time.Second)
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

	httpSrv := &http.Server{Addr: *addr, Handler: srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		httpSrv.Shutdown(context.Background())
	}()

	caps := srv.CapabilitiesSummary()
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	lanIP := lanAddress()
	fmt.Println("──────────────────────────────────────────────")
	fmt.Println(" Pulse Pro · pulsed")
	fmt.Printf("  version    : %s\n", version)
	fmt.Printf("  provider   : %s (%s)\n", prov.Name(), prov.Platform())
	fmt.Printf("  node       : %s\n", *nodeID)
	fmt.Printf("  kernel     : %s\n", caps.Kernel)
	fmt.Printf("  caps       : supported=%d partial=%d unsupported=%d\n", caps.Supported, caps.Partial, caps.Unsupported)
	fmt.Printf("  data dir   : %s\n", *dataDir)
	fmt.Printf("  local      : http://localhost:%s/?token=%s\n", portOf(*addr), *tok)
	if lanIP != "" {
		fmt.Printf("  lan        : http://%s:%s/?token=%s\n", lanIP, portOf(*addr), *tok)
	}
	fmt.Printf("  websocket  : ws://%s:%s/ws/v1/stream?token=%s\n", hostOf(*addr), portOf(*addr), *tok)
	if *peerURL != "" {
		fmt.Printf("  peer push  : %s\n", *peerURL)
	}
	if *mdnsOn {
		fmt.Printf("  mdns       : _pulse._tcp.local（每 %ds 重查询）\n", *mdnsEvery)
	}
	if rec != nil {
		fmt.Printf("  sessions   : %s（/api/v1/sessions；保留 %dd / 上限 %d）\n",
			filepath.Join(*dataDir, "sessions"), *sessKeepDays, *sessMaxKeep)
	}
	fmt.Println("──────────────────────────────────────────────")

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
	v, err := strconv.Atoi(portOf(addr))
	if err != nil {
		return 8420
	}
	return v
}

func hostOf(addr string) string {
	h, _, err := net.SplitHostPort(addr)
	if err != nil || h == "" || h == "0.0.0.0" {
		return "localhost"
	}
	return h
}

// lanAddress 取第一个非回环 IPv4，便于打印局域网地址（2.4）。
func lanAddress() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok && !ipnet.IP.IsLoopback() && ipnet.IP.To4() != nil {
			return ipnet.IP.String()
		}
	}
	return ""
}
