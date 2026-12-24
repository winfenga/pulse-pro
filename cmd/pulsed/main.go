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
	"time"

	"pulsepro/internal/model"
	"pulsepro/internal/provider"
	"pulsepro/internal/server"
)

func main() {
	addr := flag.String("addr", "0.0.0.0:8420", "监听地址（2.4：默认 0.0.0.0:8420）")
	provName := flag.String("provider", "auto", "auto | linux | mock（windows/replay 在 M2+）")
	tok := flag.String("token", "", "访问 Token（默认随机生成并打印）")
	interval := flag.Int("interval", 1000, "采集间隔 ms（100ms 高频可开关，5 章）")
	nodeID := flag.String("node", "", "节点 ID（默认主机名）")
	dataDir := flag.String("data", "", "数据目录（默认 ~/.local/share/pulse）")
	debug := flag.Bool("debug", false, "WS 调试日志（帧/发送/ack，§6.1）")
	flag.Parse()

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

	prov, err := provider.New(*provName, provider.Config{NodeID: *nodeID, IntervalMs: *interval})
	if err != nil {
		log.Fatal(err)
	}
	if err := prov.Start(ctx); err != nil {
		log.Fatal(err)
	}
	defer prov.Stop()

	store := model.NewStore()
	hub := server.NewHub()
	srv := server.New(prov, store, hub, *tok, *nodeID, *dataDir)
	server.SetDebug(*debug)

	// 采集循环：Collect -> Store(发号) -> Hub 广播；进程表同拍更新。
	tick := func() {
		samples, err := prov.Collect(ctx)
		if err != nil {
			log.Printf("collect: %v", err)
		}
		assigned := store.Push(samples)
		hub.BroadcastSamples(assigned)
		if procs, err := prov.Processes(ctx); err == nil {
			store.SetProcesses(procs)
		}
	}
	tick() // 先采一拍，Web 首屏即有数据
	go func() {
		t := time.NewTicker(time.Duration(*interval) * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				tick()
			}
		}
	}()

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
