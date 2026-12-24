package provider

import (
	"context"
	"math"
	"math/rand"
	"time"

	"pulsepro/internal/model"
)

// MockProvider：合成数据（附录 D.4：WSL2 与 CI 一律用 replay/mock 驱动开发）。
// 覆盖 Linux 拿不到的域：功耗、温度、风扇、GPU、电池、每进程能耗归因（estimate=true）。
type MockProvider struct {
	cfg   Config
	t0    time.Time
	procs []mockProc
	rnd   *rand.Rand
}

type mockProc struct {
	pid  int
	name string
	amp  float64
	ph   float64
	rss  int64
}

func NewMockProvider(cfg Config) *MockProvider {
	return &MockProvider{cfg: cfg, t0: time.Now(), rnd: rand.New(rand.NewSource(42)),
		procs: []mockProc{
			{1001, "pulse-demo", 22, 0.0, 420 << 20},
			{2002, "chrome", 15, 1.3, 1900 << 20},
			{3003, "node", 9, 2.1, 640 << 20},
			{4004, "python3", 30, 0.7, 2600 << 20},
			{5005, "blender", 12, 3.9, 1200 << 20},
		}}
}

func (p *MockProvider) Name() string     { return "mock" }
func (p *MockProvider) Platform() string { return "linux" }

func (p *MockProvider) Start(ctx context.Context) error { return nil }
func (p *MockProvider) Stop() error                     { return nil }

func (p *MockProvider) Capabilities() []model.CapabilityEntry {
	keys := []struct {
		k, u string
		attr bool
	}{
		{"cpu.total.util", "%", false}, {"cpu.core0.util", "%", false},
		{"memory.total.bytes", "bytes", false}, {"memory.used.bytes", "bytes", true},
		{"memory.used.percent", "%", false},
		{"power.cpu.package", "W", false}, {"power.process.estimate", "W", true},
		{"power.gpu.0.watts", "W", true},
		{"cooling.cpu.temp_c", "C", false}, {"cooling.fan1.rpm", "RPM", false},
		{"gpu.0.util", "%", true}, {"gpu.0.vram.bytes", "bytes", true}, {"gpu.0.temp_c", "C", false},
		{"gpu.0.vram.process", "bytes", true},
		{"net.eth0.rx.bps", "bps", true}, {"net.eth0.tx.bps", "bps", true},
		{"disk.sda.read.bps", "bps", true}, {"disk.sda.write.bps", "bps", true},
		{"disk.sda.read.iops", "iops", true}, {"disk.sda.write.iops", "iops", true},
		{"process.cpu.util", "%", true}, {"process.mem.rss", "bytes", true},
		{"process.io.read.bps", "bps", true}, {"process.io.write.bps", "bps", true},
		{"battery.capacity.percent_capacity", "percent_capacity", false},
		{"battery.voltage.volts", "V", false}, {"battery.power.watts", "W", false},
		{"battery.health.percent", "percent", false},
		{"system.load1", "count", false}, {"system.uptime_s", "s", false},
		{"system.process.count", "count", false}, {"psi.cpu.some", "%", false},
	}
	out := make([]model.CapabilityEntry, 0, len(keys))
	for _, e := range keys {
		out = append(out, model.CapabilityEntry{MetricKey: e.k, Support: model.Supported,
			DefaultIntervalMs: 1000, ProcessAttributable: e.attr, Source: "mock", Note: "合成数据"})
	}
	return out
}

func (p *MockProvider) Collect(ctx context.Context) ([]model.Sample, error) {
	t := time.Since(p.t0).Seconds()
	ts := time.Now().UnixMilli()
	plat, node := "linux", p.cfg.NodeID
	noise := func(a float64) float64 { return (p.rnd.Float64() - 0.5) * a }
	clamp := func(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

	totalUtil := clamp(25+15*math.Sin(t/7)+noise(6), 0, 100)
	core0 := clamp(30+25*math.Sin(t/5+1)+noise(8), 0, 100)
	memUsed := 6.2e9 + 0.4e9*math.Sin(t/23)
	pkgW := clamp(42+18*math.Sin(t/11)+noise(3), 5, 125)

	out := []model.Sample{
		model.F("cpu.total.util", totalUtil, "%", "mock", ts, plat, node),
		model.F("cpu.core0.util", core0, "%", "mock", ts, plat, node),
		model.F("memory.total.bytes", 32e9, "bytes", "mock", ts, plat, node),
		model.F("memory.used.bytes", memUsed, "bytes", "mock", ts, plat, node),
		model.F("memory.used.percent", memUsed/32e9*100, "%", "mock", ts, plat, node),
		model.F("power.cpu.package", pkgW, "W", "mock", ts, plat, node),
		model.F("power.gpu.0.watts", clamp(28+20*math.Sin(t/9+2)+noise(4), 5, 250), "W", "mock", ts, plat, node),
		model.F("cooling.cpu.temp_c", clamp(55+8*math.Sin(t/17)+noise(1.5), 30, 95), "C", "mock", ts, plat, node),
		model.F("cooling.fan1.rpm", clamp(1400+350*math.Sin(t/17+0.5)+noise(40), 600, 3200), "RPM", "mock", ts, plat, node),
		model.F("gpu.0.util", clamp(35+40*math.Sin(t/6)+noise(10), 0, 100), "%", "mock", ts, plat, node),
		model.F("gpu.0.vram.bytes", 4.2e9+0.8e9*math.Sin(t/31), "bytes", "mock", ts, plat, node),
		model.F("gpu.0.temp_c", clamp(48+6*math.Sin(t/19), 30, 90), "C", "mock", ts, plat, node),
		model.F("net.eth0.rx.bps", clamp(40e6+30e6*math.Sin(t/13)+noise(5e6), 0, 1e9), "bps", "mock", ts, plat, node),
		model.F("net.eth0.tx.bps", clamp(12e6+8e6*math.Sin(t/11+2)+noise(2e6), 0, 1e9), "bps", "mock", ts, plat, node),
		model.F("disk.sda.read.bps", clamp(80e6+60e6*math.Sin(t/8), 0, 500e6), "bps", "mock", ts, plat, node),
		model.F("disk.sda.write.bps", clamp(30e6+25e6*math.Sin(t/8+1.7), 0, 500e6), "bps", "mock", ts, plat, node),
		model.F("battery.capacity.percent_capacity", 87, "percent_capacity", "mock", ts, plat, node),
		model.F("system.load1", clamp(1.2+0.8*math.Sin(t/29), 0, 16), "count", "mock", ts, plat, node),
		model.F("system.uptime_s", time.Since(p.t0).Seconds()+3600*72, "s", "mock", ts, plat, node),
		model.F("system.process.count", 284, "count", "mock", ts, plat, node),
		model.F("psi.cpu.some", clamp(totalUtil*0.3, 0, 100), "%", "mock", ts, plat, node),
	}

	// 每进程归因样本走 ProcessSamples()（main 的 tick 同拍调用），此处不重复发号。
	return out, nil
}

// procSamples 每进程归因样本（M2 / 2.2 / §6.11）：CPU 占用、RSS、IO 速率、显存、能耗归因。
// 能耗归因必须 estimate=true（E.5 两平台同口径）。
func (p *MockProvider) procSamples(t float64, ts int64, plat, node string,
	noise func(float64) float64, clamp func(float64, float64, float64) float64) []model.Sample {
	out := []model.Sample{}
	for _, pr := range p.procs {
		a := &model.Attribution{ProcessID: pr.pid, ProcessName: pr.name}
		cpu := clamp(pr.amp+8*math.Sin(t/9+pr.ph), 0, 100)
		sm := model.F("process.cpu.util", cpu, "%", "mock", ts, plat, node)
		sm.Attribution = a
		out = append(out, sm)
		sm = model.F("process.mem.rss", float64(pr.rss)+1e6*math.Sin(t/13+pr.ph), "bytes", "mock", ts, plat, node)
		sm.Attribution = &model.Attribution{ProcessID: pr.pid, ProcessName: pr.name}
		out = append(out, sm)
		sm = model.F("process.io.read.bps", clamp(40e6+20e6*math.Sin(t/11+pr.ph)+noise(4e6), 0, 500e6), "bps", "mock", ts, plat, node)
		sm.Attribution = &model.Attribution{ProcessID: pr.pid, ProcessName: pr.name}
		out = append(out, sm)
		sm = model.F("gpu.0.vram.process", float64(pr.pid%3+1)*700e6, "bytes", "mock", ts, plat, node)
		sm.Attribution = &model.Attribution{ProcessID: pr.pid, ProcessName: pr.name, GPUIndex: ptrInt(0)}
		out = append(out, sm)
		w := clamp(pr.amp+6*math.Sin(t/9+pr.ph)+noise(2), 1, 60)
		sm = model.F("power.process.estimate", w, "W", "mock", ts, plat, node)
		sm.Estimate = true
		sm.Attribution = &model.Attribution{ProcessID: pr.pid, ProcessName: pr.name}
		out = append(out, sm)
	}
	return out
}

func ptrInt(v int) *int { return &v }

// ProcessSamples 供 main 的 tick 单独取用（与 Collect 内的 procSamples 同源，避免重复发号）。
func (p *MockProvider) ProcessSamples(ctx context.Context) ([]model.Sample, error) {
	t := time.Since(p.t0).Seconds()
	ts := time.Now().UnixMilli()
	noise := func(a float64) float64 { return (p.rnd.Float64() - 0.5) * a }
	clamp := func(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }
	return p.procSamples(t, ts, "linux", p.cfg.NodeID, noise, clamp), nil
}

func (p *MockProvider) Processes(ctx context.Context) ([]model.ProcessInfo, error) {
	t := time.Since(p.t0).Seconds()
	clamp := func(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }
	out := make([]model.ProcessInfo, 0, len(p.procs)+3)
	for _, pr := range p.procs {
		out = append(out, model.ProcessInfo{PID: pr.pid, Name: pr.name, PPID: 1,
			CPUUtilPct: clamp(pr.amp+8*math.Sin(t/9+pr.ph), 0, 100), MemRSSBytes: pr.rss,
			MemPSSBytes: int64(float64(pr.rss) * 0.92), // 合成 PSS（≈RSS×0.92）
			Threads:     4 + pr.pid%37,
			IOResBytes:  int64(t*3e6) + int64(pr.pid)*1e5,
			IOWrBytes:   int64(t*1.2e6) + int64(pr.pid)*4e4,
			Cmdline:     "/usr/bin/" + pr.name})
	}
	out = append(out,
		model.ProcessInfo{PID: 1, Name: "systemd", PPID: 0, CPUUtilPct: 0.2, MemRSSBytes: 12 << 20},
		model.ProcessInfo{PID: 2, Name: "kworker", PPID: 2, CPUUtilPct: 1.1, MemRSSBytes: 0},
		model.ProcessInfo{PID: 3, Name: "pulsed", PPID: 1, CPUUtilPct: clamp(1.4+0.4*math.Sin(t/13), 0, 5), MemRSSBytes: 62 << 20,
			MemPSSBytes: 58 << 20, Threads: 9, IOResBytes: int64(t * 2e5), IOWrBytes: int64(t * 8e4)})
	return out, nil
}
