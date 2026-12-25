// why.go：pulse why（SRS 2.8「无 GUI 环境下诊断」/ 验收 H）。
// 人话结论（2.3 口径 / L.3 pulse.explain）：负载 vs 核数、Top 占用进程、温度、
// 磁盘/网络压力、阈值规则当前命中、本机能力缺口（unsupported 如实，不补 0）。
// 与 Web 端共享同一采集后端；无桌面/无 TTY 正常工作。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"

	"pulsepro/internal/alerts"
	"pulsepro/internal/model"
)

func cliWhy(argv []string) {
	fs := flag.NewFlagSet("pulse why", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	jsonOut := fs.Bool("json", false, "JSON 输出")
	provName := fs.String("provider", "auto", "auto|linux|windows|mock")
	nodeID := fs.String("node", "", "节点 ID（默认主机名）")
	topN := fs.Int("top", 8, "进程 Top N")
	fs.Parse(argv)

	out := collectData(*provName, nodeOf(*nodeID), *topN)
	metrics, _ := out["metrics"].(map[string]model.Sample)
	procs, _ := out["processes"].([]model.ProcessInfo)
	caps, _ := out["caps"].([]model.CapabilityEntry)

	// 阈值规则当前命中（2.3 人话解释同口径；基线需历史 → 首拍如实跳过）
	store := model.NewStore()
	var samples []model.Sample
	for _, s := range metrics {
		samples = append(samples, s)
	}
	store.Push(samples) // 入环供规则 Evaluate（基线需历史，首拍如实跳过）
	engine := alerts.New(alerts.DefaultRules(), os.TempDir())
	evs := engine.Evaluate(store)

	conclusions := buildConclusions(metrics, procs, evs, caps, len(samples) > 0)

	if *jsonOut {
		b, _ := json.MarshalIndent(map[string]any{
			"platform": out["platform"], "node": out["node"], "ts": out["ts"],
			"kernel": kernelOrBuildWhy(), "ncpu": runtime.NumCPU(),
			"conclusions": conclusions, "alerts": evs,
			"unsupportedCount": len(out["unsupported"].([]string)),
		}, "", " ")
		fmt.Println(string(b))
		return
	}

	fmt.Printf("══ pulse why · 无 GUI 诊断 · %v · node=%s ══\n",
		out["platform"], out["node"])
	fmt.Printf("kernel=%s ncpu=%d 采集键=%d\n", kernelOrBuildWhy(), runtime.NumCPU(), len(metrics))
	fmt.Println("── 人话结论 ──")
	for _, c := range conclusions {
		fmt.Println("  •", c)
	}
	if len(evs) > 0 {
		fmt.Println("── 阈值规则命中 ──")
		for _, e := range evs {
			fmt.Printf("  %s %s %s（%s，持续 %ds）\n", levelIco(e.Level), e.MetricKey, e.State,
				e.Message, e.DurationS)
		}
	} else {
		fmt.Println("── 阈值规则：无命中（基线规则需历史，首拍如实跳过）──")
	}
	var unsup []string
	for _, e := range caps {
		if e.Support == model.Unsupported {
			unsup = append(unsup, e.MetricKey)
		}
	}
	sort.Strings(unsup)
	if len(unsup) > 0 {
		fmt.Printf("── 本机能力缺口（%d 键，如实 unsupported 不补 0）──\n  %s\n",
			len(unsup), strings.Join(unsup[:min(8, len(unsup))], ", "))
	}
	fmt.Println("提示：pulse top = 全量硬件与进程数据；--json 机读。")
}

func levelIco(l string) string {
	switch l {
	case "critical":
		return "▲"
	case "warn":
		return "⚠"
	default:
		return "ℹ"
	}
}

func kernelOrBuildWhy() string {
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		return strings.TrimSpace(string(b))
	}
	return runtime.GOOS + "/" + runtime.GOARCH
}

// buildConclusions 人话结论（L.3 pulse.explain 口径：结论 + 关键数值 + 原因，不臆测根因）。
func buildConclusions(metrics map[string]model.Sample, procs []model.ProcessInfo,
	evs []model.Alert, caps []model.CapabilityEntry, hasData bool) []string {
	var out []string
	if !hasData {
		out = append(out, "无采集数据（provider 失败或空）——先跑 pulse top 核对能力清单")
		return out
	}
	ncpu := runtime.NumCPU()
	if load, ok := metrics["system.load1"]; ok && load.Value != nil {
		v := load.Val()
		if v > float64(ncpu)*0.9 {
			out = append(out, fmt.Sprintf("负载 %.2f ≈ %d 核满载：CPU 是瓶颈（load1/核=%.2f）",
				v, ncpu, v/float64(ncpu)))
		} else if v > float64(ncpu)*0.5 {
			out = append(out, fmt.Sprintf("负载 %.2f / %d 核：中等偏高（%.0f%%）", v, ncpu, v/float64(ncpu)*100))
		}
	}
	if len(procs) > 0 {
		p := procs[0]
		out = append(out, fmt.Sprintf("占用最高进程：%s(pid %d) CPU %.1f%% / RSS %.0fMB",
			p.Name, p.PID, p.CPUUtilPct, float64(p.MemRSSBytes)/1048576))
	}
	for _, k := range []string{"cooling.cpu.temp_c", "gpu.0.temp_c"} {
		if s, ok := metrics[k]; ok && s.Value != nil {
			if s.Val() > 80 {
				out = append(out, fmt.Sprintf("%s = %.1f℃ 偏高（>80℃）：散热/功耗墙风险", k, s.Val()))
			}
		}
	}
	if s, ok := metrics["memory.used.percent"]; ok && s.Value != nil && s.Val() > 85 {
		out = append(out, fmt.Sprintf("内存已用 %.1f%%：接近水位，注意 OOM/换页", s.Val()))
	}
	// 磁盘 IO 压力
	var rbps, wbps float64
	for k, s := range metrics {
		if strings.HasSuffix(k, "disk.read.bps") || strings.HasSuffix(k, ".write.bps") {
			if strings.HasSuffix(k, "read.bps") {
				rbps += s.Val()
			} else {
				wbps += s.Val()
			}
		}
	}
	if rbps+wbps > 100<<20 {
		out = append(out, fmt.Sprintf("磁盘吞吐 R %.0fMB/s + W %.0fMB/s：IO 压力明显",
			rbps/1048576, wbps/1048576))
	}
	// 能力缺口
	unsup := 0
	for _, e := range caps {
		if e.Support == model.Unsupported {
			unsup++
		}
	}
	if unsup > 0 {
		out = append(out, fmt.Sprintf("本机 %d 个采集键 unsupported（WSL2/虚机常见：GPU/NVMe/电池/PSI 等）——如实标注，不补 0", unsup))
	}
	for _, e := range evs {
		out = append(out, "规则命中："+e.Message)
	}
	if len(out) == 0 {
		out = append(out, "未见明显瓶颈：CPU/内存/温度/磁盘均在常规区间（关键数值见 pulse top）")
	}
	return out
}
