// top.go：pulse top（SRS 2.8「全部硬件与进程数据」/ 验收 H「无桌面环境下正常工作」）。
// 与 Web 端共享同一采集后端（internal/provider 同一套 Collect/Processes/ProcessSamples）。
// 无 TTY 要求：纯行输出（isatty 且 -watch 时才用 \r 刷新）。--json 机读。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"pulsepro/internal/model"
	"pulsepro/internal/provider"
)

func cliTop(argv []string) {
	fs := flag.NewFlagSet("pulse top", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	jsonOut := fs.Bool("json", false, "JSON 输出")
	watch := fs.Float64("watch", 0, "刷新间隔秒（0=单次；isatty 时 \r 刷新）")
	topN := fs.Int("top", 15, "进程 Top N")
	provName := fs.String("provider", "auto", "auto|linux|windows|mock")
	nodeID := fs.String("node", "", "节点 ID（默认主机名）")
	fs.Parse(argv)

	collect := func() map[string]any {
		return collectData(*provName, nodeOf(*nodeID), *topN)
	}

	if *jsonOut {
		b, _ := json.MarshalIndent(collect(), "", " ")
		fmt.Println(string(b))
		return
	}
	tty := isattyStdout()
	for {
		out := collect()
		renderTop(out)
		if *watch <= 0 {
			return
		}
		if tty {
			time.Sleep(time.Duration(*watch * float64(time.Second)))
			fmt.Print("\033[H\033[2J")
		} else {
			fmt.Println(strings.Repeat("-", 40))
			time.Sleep(time.Duration(*watch * float64(time.Second)))
		}
	}
}

// collectData 一次采集（top/why 共用；与 Web 端同一 provider 路径）。
func collectData(provName, nodeID string, topN int) map[string]any {
	prov, err := provider.New(provName, provider.Config{NodeID: nodeID, Debug: false})
	if err != nil {
		fmt.Fprintln(os.Stderr, "provider:", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	prov.Start(ctx)
	defer prov.Stop()
	samples, _ := prov.Collect(ctx)
	procs, _ := prov.Processes(ctx)
	ps, _ := prov.ProcessSamples(ctx)
	samples = append(samples, ps...)
	latest := map[string]model.Sample{}
	for _, s := range samples {
		if s.Value != nil {
			latest[s.MetricKey] = s
		}
	}
	sort.Slice(procs, func(i, j int) bool {
		if procs[i].CPUUtilPct != procs[j].CPUUtilPct {
			return procs[i].CPUUtilPct > procs[j].CPUUtilPct
		}
		return procs[i].MemRSSBytes > procs[j].MemRSSBytes
	})
	if topN > 0 && len(procs) > topN {
		procs = procs[:topN]
	}
	return map[string]any{
		"platform":    prov.Platform(),
		"node":        nodeID,
		"ts":          time.Now().UnixMilli(),
		"metrics":     latest,
		"processes":   procs,
		"procCount":   len(procs),
		"caps":        prov.Capabilities(),
		"unsupported": unsupportedKeys(latest),
	}
}

func renderTop(out map[string]any) {
	metrics, _ := out["metrics"].(map[string]model.Sample)
	procs, _ := out["processes"].([]model.ProcessInfo)
	fmt.Printf("══ pulse top · %v · node=%s · ts=%s ══\n",
		out["platform"], out["node"], time.UnixMilli(int64(out["ts"].(int64))).Format("15:04:05"))
	groups := []struct {
		name string
		re   func(string) bool
	}{
		{"CPU", func(k string) bool { return strings.HasPrefix(k, "cpu.") || k == "system.load1" }},
		{"内存", func(k string) bool { return strings.HasPrefix(k, "memory.") }},
		{"功耗/温度", func(k string) bool { return strings.HasPrefix(k, "power.") || strings.Contains(k, "temp_c") }},
		{"GPU", func(k string) bool { return strings.HasPrefix(k, "gpu.") || strings.HasPrefix(k, "engine.") }},
		{"磁盘", func(k string) bool { return strings.HasPrefix(k, "disk.") }},
		{"网络", func(k string) bool { return strings.HasPrefix(k, "net.") }},
		{"电池", func(k string) bool { return strings.HasPrefix(k, "battery.") }},
		{"系统", func(k string) bool { return strings.HasPrefix(k, "system.") }},
	}
	used := map[string]bool{}
	for _, g := range groups {
		var lines []string
		keys := make([]string, 0)
		for k := range metrics {
			if g.re(k) {
				keys = append(keys, k)
				used[k] = true
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			s := metrics[k]
			est := ""
			if s.Estimate {
				est = " (estimate)"
			}
			lines = append(lines, fmt.Sprintf("  %-34s %10.2f %-8s [%s]%s", k, s.Val(), s.Unit, s.Quality, est))
		}
		if len(lines) == 0 {
			lines = append(lines, "  （本机不可用——能力清单 unsupported，不补 0）")
		}
		fmt.Printf("── %s ──\n%s\n", g.name, strings.Join(lines, "\n"))
	}
	var rest []string
	for k := range metrics {
		if !used[k] {
			rest = append(rest, k)
		}
	}
	if len(rest) > 0 {
		sort.Strings(rest)
		fmt.Printf("── 其他（%d 键，--json 看全量）──\n  %s\n", len(rest), strings.Join(rest[:min(6, len(rest))], ", "))
	}
	fmt.Printf("── 进程 Top %d（CPU%%/RSS 排序）──\n", len(procs))
	fmt.Printf("  %6s %-24s %8s %10s %6s\n", "PID", "名称", "CPU%", "RSS", "线程")
	for _, p := range procs {
		fmt.Printf("  %6d %-24.24s %8.1f %10s %6d\n", p.PID, p.Name, p.CPUUtilPct,
			fmtBytes(int64(p.MemRSSBytes)), p.Threads)
	}
	fmt.Println("提示：pulse why = 无 GUI 诊断（人话结论）；--json 机读全量。")
}

func unsupportedKeys(latest map[string]model.Sample) []string {
	var out []string
	for k := range latest {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func fmtBytes(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1fGB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.0fMB", float64(b)/(1<<20))
	default:
		return fmt.Sprintf("%.0fKB", float64(b)/(1<<10))
	}
}

func nodeOf(n string) string {
	if n != "" {
		return n
	}
	if hn, err := os.Hostname(); err == nil {
		return hn
	}
	return "pulse-node"
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
