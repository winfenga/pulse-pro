//go:build ignore

// tools/linprobe.go — M6 定位：linux provider Start/Collect 分段计时（go run tools/linprobe.go）。
package main

import (
	"context"
	"time"

	"pulsepro/internal/provider"
)

func main() {
	p := provider.NewLinuxProvider(provider.Config{NodeID: "lp", IntervalMs: 1000})
	t := time.Now()
	if err := p.Start(context.Background()); err != nil {
		println("start err:", err.Error())
	}
	println("start_ms=", time.Since(t).Milliseconds())
	t = time.Now()
	s, err := p.Collect(context.Background())
	println("collect_ms=", time.Since(t).Milliseconds(), "n=", len(s), "err=", err != nil)
	t = time.Now()
	pr, _ := p.Processes(context.Background())
	println("procs_ms=", time.Since(t).Milliseconds(), "n=", len(pr))
	t = time.Now()
	ps, _ := p.ProcessSamples(context.Background())
	println("psamp_ms=", time.Since(t).Milliseconds(), "n=", len(ps))
	for _, sm := range s {
		if sm.MetricKey == "ebpf.sched_switch.per_s" {
			println("ebpf sample:", sm.Value != nil)
		}
	}
}
