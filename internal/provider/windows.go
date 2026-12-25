//go:build windows

package provider

// WindowsNativeProvider（SRS 2.1 / 附录 E.2 / E.3 / M7）：
//   - PDH（pdh.dll）标量：CPU 总占用、Processor Information 性能百分比、可用内存、系统线程/队列
//   - WMI 性能计数器流（Win32_PerfFormattedData_*，~1s）：每核 CPU、每进程 CPU/RSS/私有字节/IO/线程、
//     GPU Engine 占用、GPU Adapter/Process Memory 显存、磁盘 bps+iops、网卡 bps
//     （PDH 通配实例数组在本机返回 PDH_NO_DATA，故每实例走 WMI 流，source=wmi-perf 如实标注）
//   - D3DKMT（gdi32.dll）：适配器发现 + 温度(0.1℃)/功耗(0.1%)/风扇/显存频率（失败则如实缺失）
//   - WMI + powercfg（互操作，E.1/E.8）：系统/CPU/电池/磁盘型号/网卡/显卡、电池健康度
//   - LibreHardwareMonitor Web（E.8）：CPU 封装功耗、CPU/GPU 温度、风扇、时钟（PDH/D3DKMT 覆盖不到的域）
//   - NVML（nvidia-smi.exe）：存在时兜底 GPU 功耗/温度（本机 AMD 无 → 如实 unsupported）
// 口径：缺失 = null（不补 0）；WMI/LHM/估算一律标 source 与 estimate=true（G.2）。

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"pulsepro/internal/model"
)

var (
	modkernel32            = syscall.NewLazyDLL("kernel32.dll")
	procGetSystemPowerStat = modkernel32.NewProc("GetSystemPowerStatus")
	procGetTickCount64     = modkernel32.NewProc("GetTickCount64")
	procGlobalMemoryStatus = modkernel32.NewProc("GlobalMemoryStatusEx")
	procCreateToolhelp32   = modkernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32First     = modkernel32.NewProc("Process32FirstW")
	procProcess32Next      = modkernel32.NewProc("Process32NextW")
)

type systemPowerStatus struct {
	ACLineStatus     byte
	BatteryFlag      byte
	BatteryLifePct   byte
	SystemStatusFlag byte
	BatteryLifeTimeS uint32
	BatteryFullLifeS uint32
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type processEntry32 struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

func getSystemPowerStatus() (systemPowerStatus, bool) {
	var s systemPowerStatus
	r, _, _ := procGetSystemPowerStat.Call(uintptr(unsafe.Pointer(&s)))
	if r == 0 {
		return s, false
	}
	return s, true
}

func getTickCount64() uint64 {
	r, _, _ := procGetTickCount64.Call()
	return uint64(r)
}

func globalMemoryStatus() (memoryStatusEx, bool) {
	var m memoryStatusEx
	m.Length = uint32(unsafe.Sizeof(m))
	r, _, _ := procGlobalMemoryStatus.Call(uintptr(unsafe.Pointer(&m)))
	if r == 0 {
		return m, false
	}
	return m, true
}

// snapshotProcesses 用 CreateToolhelp32Snapshot 枚举进程（pid/名称/父 pid/线程数）。
func snapshotProcesses() []model.ProcessInfo {
	snap, _, _ := procCreateToolhelp32.Call(0x00000002, 0) // TH32CS_SNAPPROCESS
	if snap == ^uintptr(0) || snap == 0 {
		return nil
	}
	defer syscall.CloseHandle(syscall.Handle(snap))
	var out []model.ProcessInfo
	var pe processEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	r, _, _ := procProcess32First.Call(snap, uintptr(unsafe.Pointer(&pe)))
	for r != 0 {
		out = append(out, model.ProcessInfo{
			PID:     int(pe.ProcessID),
			Name:    utf16PtrString(&pe.ExeFile[0]),
			PPID:    int(pe.ParentProcessID),
			Threads: int(pe.Threads),
		})
		r, _, _ = procProcess32Next.Call(snap, uintptr(unsafe.Pointer(&pe)))
	}
	return out
}

// WindowsProvider 见文件头说明。
type WindowsProvider struct {
	cfg         Config
	mu          sync.Mutex
	start       time.Time
	lastCollect time.Time
	pdhQuery    uintptr
	counters    map[string]uintptr // role -> PDH 句柄（标量）；缺失角色不登记（如实）
	missing     map[string]string  // role -> 失败原因
	adapters    []d3dkmtAdapter
	d3dkmtCache map[uintptr]d3dkmtCacheEnt // M8 N2：D3DKMT perf 缓存（慢 WDDM 调用，~500ms/次）
	lhm         *lhmLayer
	wmi         *wmiLayer
	perf        *perfLayer
	nvsmi       string
	d3dkmtOK    bool // D3DKMT 性能数据查询是否在位（首适配器探针）
	caps        []model.CapabilityEntry
	ncpu        int
	lastProcs   []model.ProcessInfo
	lastProcCPU map[int]float64
	pkgW        float64 // 最近整机 CPU 功耗（LHM），每进程能耗归因用
	pkgWAt      int64
}

func NewWindowsProvider(cfg Config) *WindowsProvider {
	return &WindowsProvider{cfg: cfg, counters: map[string]uintptr{},
		missing: map[string]string{}, ncpu: runtime.NumCPU(),
		lastProcCPU: map[int]float64{}, d3dkmtCache: map[uintptr]d3dkmtCacheEnt{}}
}

// d3dkmtPerfTTL M8 N2：D3DKMT perf 缓存周期——D3DKMTQueryAdapterInfo 是慢 WDDM 调用
// （实测 ~250–500ms/适配器，占 Collect 96%）；温度/功耗/风扇是慢变量，15s 足够（source=d3dkmt 如实）。
const d3dkmtPerfTTL = 15 * time.Second

type d3dkmtCacheEnt struct {
	at time.Time
	pd d3dkmtAdapterPerfData
	ok bool
}

// newWindowsProvider 工厂入口（provider.New 用；非 Windows 平台见 provider_windows_stub.go）。
func newWindowsProvider(cfg Config) (Provider, error) { return NewWindowsProvider(cfg), nil }

func (p *WindowsProvider) Name() string     { return "windows" }
func (p *WindowsProvider) Platform() string { return "windows" }

// counterSpecs：PDH 标量计数器（通配实例数组在本机 NO_DATA，每实例改走 WMI 流）。
var counterSpecs = []struct {
	role   string
	path   string
	format uint32 // pdhFmtDouble | pdhFmtLarge
}{
	{"cpu_total", `\Processor(_Total)\% Processor Time`, pdhFmtDouble},
	{"cpu_perf", `\Processor Information(_Total)\% Processor Performance`, pdhFmtDouble},
	{"mem_avail", `\Memory\Available MBytes`, pdhFmtDouble},
	{"sys_threads", `\System\Threads`, pdhFmtDouble},
	{"sys_queue", `\System\Processor Queue Length`, pdhFmtDouble},
}

func (p *WindowsProvider) Start(ctx context.Context) error {
	p.start = time.Now()
	p.lastCollect = time.Now()
	q, err := pdhOpenQuery()
	if err != nil {
		return err
	}
	p.pdhQuery = q
	for _, cs := range counterSpecs {
		hc, err := pdhAddCounter(q, cs.path)
		if err != nil {
			p.missing[cs.role] = err.Error()
			continue
		}
		p.counters[cs.role] = hc
	}
	// 速率型计数器需要至少两次采集才有首个有效值（PDH 语义）
	_ = pdhCollectQuery(q)

	p.adapters = enumerateD3DKMTAdapters()
	for _, a := range p.adapters {
		if _, ok := d3dkmtPerfData(a.Handle); ok {
			p.d3dkmtOK = true
			break
		}
	}
	for _, c := range []string{"nvidia-smi", `C:\Windows\System32\nvidia-smi.exe`, `C:\Program Files\NVIDIA Corporation\NVSMI\nvidia-smi.exe`} {
		if path, err := exec.LookPath(c); err == nil {
			p.nvsmi = path
			break
		}
	}
	p.lhm = newLHMLayer()
	p.lhm.start()
	p.wmi = &wmiLayer{}
	startWMIRefresher(p.wmi, ctx)
	p.perf = &perfLayer{}
	p.perf.start()
	p.caps = p.buildCaps()
	return nil
}

func (p *WindowsProvider) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	pdhCloseQuery(p.pdhQuery)
	p.pdhQuery = 0
	if p.perf != nil {
		p.perf.stop() // M8 N2：回收常驻 powershell（旧：断管孤儿累积，实测 6 个 ×61MB）
	}
	return nil
}

func (p *WindowsProvider) hasRole(role string) bool {
	_, ok := p.counters[role]
	return ok
}

func (p *WindowsProvider) buildCaps() []model.CapabilityEntry {
	caps := []model.CapabilityEntry{}
	add := func(key string, support string, interval int, attr bool, ctrl bool, src, note string) {
		caps = append(caps, model.CapabilityEntry{MetricKey: key, Support: support,
			DefaultIntervalMs: interval, ProcessAttributable: attr, Controllable: ctrl, Source: src, Note: note})
	}
	miss := func(role string) string {
		if m, ok := p.missing[role]; ok {
			return "计数器缺失：" + m
		}
		return ""
	}
	pdhSup := func(role string) (string, string) {
		if p.hasRole(role) {
			return model.Supported, ""
		}
		return model.Unsupported, miss(role)
	}
	// WMI 性能流在位与否（启动后 ~1-2s 首帧）
	perfSup := func() (string, string) {
		if s := p.perf.snapshot(); s.HaveData {
			return model.Supported, ""
		}
		return model.Partial, "WMI 性能流首帧未到（~1-2s）"
	}

	sup, note := pdhSup("cpu_total")
	add("cpu.total.util", sup, 1000, false, false, "pdh", note)
	sup, note = perfSup()
	for i := 0; i < p.ncpu; i++ {
		add(fmt.Sprintf("cpu.core%d.util", i), sup, 1000, false, false, "wmi-perf",
			"Win32_PerfFormattedData_PerfOS_Processor"+sep(note))
	}
	sup, note = pdhSup("cpu_perf")
	add("cpu.total.performance.percent", sup, 1000, false, false, "pdh",
		"标称频率比值（Processor Information），非绝对 MHz"+sep(note))
	add("memory.total.bytes", model.Supported, 1000, false, false, "kernel32", "")
	sup, note = pdhSup("mem_avail")
	add("memory.used.bytes", sup, 1000, true, false, "kernel32+pdh", "GlobalMemoryStatusEx - Available MBytes"+sep(note))
	add("memory.used.percent", sup, 1000, false, false, "kernel32+pdh", "")
	add("memory.available.bytes", sup, 1000, false, false, "kernel32+pdh", "")
	add("system.uptime_s", model.Supported, 5000, false, false, "kernel32", "GetTickCount64")
	sup, note = pdhSup("sys_threads")
	add("system.thread.count", sup, 5000, false, false, "pdh", note)
	sup, note = pdhSup("sys_queue")
	add("system.processor.queue", sup, 1000, false, false, "pdh", note)
	add("system.process.count", model.Supported, 5000, false, false, "kernel32", "CreateToolhelp32Snapshot")
	add("psi.cpu.some", model.Unsupported, 1000, false, false, "pdh", "Windows 无 PSI；等价用 system.processor.queue")

	sup, note = perfSup()
	add("disk.<dev>.read.bps", sup, 1000, true, false, "wmi-perf",
		"PhysicalDisk 实例名带盘序号（如 0 C:）"+sep(note))
	add("disk.<dev>.write.bps", sup, 1000, true, false, "wmi-perf", "")
	add("disk.<dev>.read.iops", sup, 1000, true, false, "wmi-perf", "DiskReadsPersec / DiskWritesPersec")
	add("disk.<dev>.write.iops", sup, 1000, true, false, "wmi-perf", "")
	if w, _, _, ok := p.wmi.snapshot(); ok && len(w.Disk) > 0 {
		names := make([]string, 0, len(w.Disk))
		for _, d := range w.Disk {
			names = append(names, fmt.Sprintf("%d=%s", d.Index, d.Model))
		}
		add("disk.model", model.Supported, 30000, false, false, "wmi", strings.Join(names, "; "))
	} else {
		add("disk.model", model.Partial, 30000, false, false, "wmi", "WMI 未就绪或无磁盘")
	}
	add("net.<iface>.rx.bps", sup, 1000, true, false, "wmi-perf", "Network Interface 实例名 = 网卡名（小写下划线化）"+sep(note))
	add("net.<iface>.tx.bps", sup, 1000, true, false, "wmi-perf", "")

	for _, k := range []string{"process.cpu.util", "process.mem.rss", "process.mem.pss",
		"process.io.read.bps", "process.io.write.bps"} {
		n := "Win32_PerfFormattedData_PerfProc_Process"
		if k == "process.mem.pss" {
			n += "（PrivateBytes，语义近似 smaps Pss，已标注）"
		}
		add(k, sup, 1000, true, false, "wmi-perf", n+sep(note))
	}
	add("process.thread.count", sup, 5000, true, false, "wmi-perf", "ThreadCount")

	// GPU
	gpuSup, gpuNote := perfSup()
	nGPU := len(p.adapters)
	if nGPU == 0 {
		nGPU = 1
	}
	for i := 0; i < nGPU; i++ {
		id := fmt.Sprintf("gpu.%d", i)
		add(id+".util", gpuSup, 1000, true, false, "wmi-perf",
			"GPU Engine UtilizationPercentage 按引擎均值"+sep(gpuNote))
		add(id+".engine.<type>.util", gpuSup, 1000, true, false, "wmi-perf", "按 engtype_ 分组（名称含空格则归一）")
	}
	add("gpu.0.vram.bytes", gpuSup, 1000, true, false, "wmi-perf",
		"GPU Adapter Memory DedicatedUsage 按适配器 LUID 汇总"+sep(gpuNote))
	add("gpu.0.vram.committed.bytes", gpuSup, 5000, false, false, "wmi-perf", "GPU Adapter Memory TotalCommitted")
	add("gpu.0.vram.process", gpuSup, 1000, true, false, "wmi-perf", "GPU Process Memory（实例名带 pid_）"+sep(gpuNote))
	switch {
	case len(p.adapters) == 0:
		add("gpu.0.temp_c", model.Unsupported, 1000, false, false, "d3dkmt", "D3DKMT 未发现适配器")
	case !p.d3dkmtOK:
		add("gpu.0.temp_c", model.Partial, 1000, false, false, "d3dkmt", "适配器在位但 ADAPTER_PERFDATA 查询失败（驱动/类型不支持）")
	default:
		add("gpu.0.temp_c", model.Supported, 1000, false, false, "d3dkmt", "D3DKMT_ADAPTER_PERFDATA.Temperature（0.1℃）")
		add("gpu.0.power.percent", model.Supported, 1000, false, false, "d3dkmt", "Power 字段（0.1% 单位，非瓦数）")
		add("gpu.0.fan.rpm", model.Partial, 1000, false, true, "d3dkmt", "FanRPM（部分驱动填 0）")
		add("gpu.0.memory.clock_mhz", model.Supported, 5000, false, false, "d3dkmt", "MemoryFrequency Hz")
	}
	if p.nvsmi != "" {
		add("power.gpu.0.watts", model.Supported, 1000, false, false, "nvml", "nvidia-smi power.draw")
	} else {
		add("power.gpu.0.watts", model.Partial, 1000, false, false, "lhm",
			"需 LibreHardwareMonitor Web Server（D3DKMT 只有 0.1% 单位功耗）")
	}

	// 功耗 / 温度 / 风扇（LHM）
	if _, ok := p.lhm.readings(); ok {
		add("power.cpu.package", model.Supported, 1000, false, false, "lhm", "LibreHardwareMonitor CPU Package Power")
		add("cooling.cpu.temp_c", model.Supported, 1000, false, false, "lhm", "LHM CPU 温度")
		add("cooling.fan.gpu.rpm", model.Partial, 1000, false, true, "lhm", "LHM 风扇（按命名匹配）")
		add("cpu.total.clock_mhz", model.Supported, 5000, false, false, "lhm", "LHM CPU 时钟")
	} else {
		add("power.cpu.package", model.Unsupported, 1000, false, false, "lhm",
			"需安装 LibreHardwareMonitor 并开启 Options → Remote Web Server（:8085/data.json）")
		add("cooling.cpu.temp_c", model.Unsupported, 1000, false, false, "lhm", "同上")
		add("cooling.fan.gpu.rpm", model.Unsupported, 1000, false, true, "lhm", "同上")
		add("cpu.total.clock_mhz", model.Unsupported, 5000, false, false, "lhm", "同上")
	}

	// 电池
	if w, _, _, ok := p.wmi.snapshot(); ok && len(w.Batt) > 0 {
		add("battery.capacity.percent_capacity", model.Supported, 5000, false, false, "wmi", "Win32_Battery EstimatedChargeRemaining")
		add("battery.voltage.volts", model.Partial, 5000, false, false, "wmi", "DesignVoltage（设计电压，estimate=true）")
		add("battery.time_to_empty.s", model.Partial, 5000, false, false, "wmi", "EstimatedRunTime×60（estimate=true）")
		add("battery.status", model.Supported, 5000, false, false, "wmi", "BatteryStatus 原样编码（1 放电 / 2 充电 / 3 满）")
		if p.wmiBattOK() {
			add("battery.health.percent", model.Partial, 3600000, false, false, "powercfg", "满充/设计容量（estimate=true）")
		} else {
			add("battery.health.percent", model.Unsupported, 3600000, false, false, "powercfg", "powercfg /batteryreport 不可用")
		}
		add("battery.power.watts", model.Partial, 5000, false, false, "estimated", "满充容量 / 剩余时间估算（estimate=true）")
	} else {
		for _, k := range []string{"battery.capacity.percent_capacity", "battery.voltage.volts",
			"battery.time_to_empty.s", "battery.status", "battery.health.percent", "battery.power.watts"} {
			add(k, model.Unsupported, 5000, false, false, "wmi", "无电池（桌面机）或 WMI 未就绪")
		}
	}

	// eBPF / ETW（SRS E.6：Windows 侧以 ETW 承担等价角色）
	for _, k := range []string{"ebpf.syscall", "ebpf.btf", "ebpf.tracepoints"} {
		add(k, model.Unsupported, 5000, false, false, "bpf", "Windows 无 eBPF；等价下钻走 ETW")
	}
	if _, _, etw, ok := p.wmi.snapshot(); ok {
		for name, on := range etw {
			s := model.Unsupported
			if on {
				s = model.Supported
			}
			add("etw."+name, s, 300000, false, false, "etw",
				"logman 探测内核提供者（实时会话归因未做，M7 范围外如实标注）")
		}
	} else {
		add("etw.probe", model.Partial, 300000, false, false, "etw", "logman 未就绪")
	}
	return caps
}

func (p *WindowsProvider) wmiBattOK() bool {
	_, b, _, ok := p.wmi.snapshot()
	return ok && b.OK
}

func sep(note string) string {
	if note == "" {
		return ""
	}
	return "；" + note
}

// --- 采样 ---

func (p *WindowsProvider) Collect(ctx context.Context) ([]model.Sample, error) {
	now := time.Now()
	ts := now.UnixMilli()
	plat, node := "windows", p.cfg.NodeID
	var out []model.Sample
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pdhQuery == 0 {
		return nil, fmt.Errorf("windows provider: PDH 查询未打开")
	}
	// M8 N2：-debug 子段计时（collect 实测 ~650ms/tick，定位大头）
	var dPdh, dSnap, dD3dk, dLhm, dSmi, dWmi time.Duration
	tSub := time.Now()
	_ = pdhCollectQuery(p.pdhQuery)
	dPdh = time.Since(tSub)
	perf := p.perf.snapshot()

	add := func(key string, v float64, unit, src string) {
		out = append(out, model.F(key, v, unit, src, ts, plat, node))
	}
	addEst := func(key string, v float64, unit, src string) {
		sm := model.F(key, v, unit, src, ts, plat, node)
		sm.Estimate = true
		out = append(out, sm)
	}

	// --- CPU（PDH 标量 + WMI 每核）---
	if v, ok := pdhValueDouble(p.counters["cpu_total"]); ok {
		add("cpu.total.util", v, "%", "pdh")
	}
	for _, c := range perf.Cores {
		if c.Name == "_Total" {
			continue
		}
		if idx, err := strconv.Atoi(c.Name); err == nil && idx >= 0 {
			add(fmt.Sprintf("cpu.core%d.util", idx), c.PercentProcessorTime, "%", "wmi-perf")
		}
	}
	if v, ok := pdhValueDouble(p.counters["cpu_perf"]); ok {
		add("cpu.total.performance.percent", v, "%", "pdh")
	}

	// --- 内存 ---
	if m, ok := globalMemoryStatus(); ok {
		add("memory.total.bytes", float64(m.TotalPhys), "bytes", "kernel32")
		add("memory.used.bytes", float64(m.TotalPhys-m.AvailPhys), "bytes", "kernel32")
		add("memory.used.percent", float64(m.TotalPhys-m.AvailPhys)/float64(m.TotalPhys)*100, "%", "kernel32")
	}
	if v, ok := pdhValueDouble(p.counters["mem_avail"]); ok {
		add("memory.available.pdh.mbytes", v, "MB", "pdh")
	}

	// --- 系统 ---
	if t := getTickCount64(); t > 0 {
		add("system.uptime_s", float64(t)/1000, "s", "kernel32")
	}
	if procs := func() []model.ProcessInfo {
		tSub = time.Now()
		defer func() { dSnap = time.Since(tSub) }()
		return snapshotProcesses()
	}(); len(procs) > 0 {
		add("system.process.count", float64(len(procs)), "count", "kernel32")
	}
	if v, ok := pdhValueDouble(p.counters["sys_threads"]); ok {
		add("system.thread.count", v, "count", "pdh")
	}
	if v, ok := pdhValueDouble(p.counters["sys_queue"]); ok {
		add("system.processor.queue", v, "count", "pdh")
	}

	// --- 磁盘（WMI 流已是速率）---
	for _, d := range perf.Disk {
		name := diskInstanceKey(d.Name)
		add("disk."+name+".read.bps", d.DiskReadBytesPersec, "bps", "wmi-perf")
		add("disk."+name+".write.bps", d.DiskWriteBytesPersec, "bps", "wmi-perf")
		add("disk."+name+".read.iops", d.DiskReadsPersec, "iops", "wmi-perf")
		add("disk."+name+".write.iops", d.DiskWritesPersec, "iops", "wmi-perf")
	}

	// --- 网络 ---
	for _, n := range perf.Net {
		name := netInstanceKey(n.Name)
		add("net."+name+".rx.bps", n.BytesReceivedPersec, "bps", "wmi-perf")
		add("net."+name+".tx.bps", n.BytesSentPersec, "bps", "wmi-perf")
	}

	// --- GPU：WMI 流引擎/显存 + D3DKMT 传感器 ---
	engSum, engN := 0.0, 0
	byType := map[string][]float64{}
	for _, e := range perf.GPUEng {
		engSum += e.UtilizationPercentage
		engN++
		t := gpuEngineType(e.Name)
		byType[t] = append(byType[t], e.UtilizationPercentage)
	}
	if engN > 0 {
		add("gpu.0.util", engSum/float64(engN), "%", "wmi-perf")
		for t, vs := range byType {
			s := 0.0
			for _, v := range vs {
				s += v
			}
			add("gpu.0.engine."+t+".util", s/float64(len(vs)), "%", "wmi-perf")
		}
	}
	// 适配器分段（luid_..._phys_N）按出现顺序编号；D3DKMT 的 LUID 在部分驱动上回 0，不做跨源匹配
	luidIdx := map[string]int{}
	perAdapter := map[int]float64{}
	committed := float64(0)
	for _, m := range perf.GPUMem {
		if m.Name == "_Total" {
			continue
		}
		committed += float64(m.TotalCommitted)
		idx, ok := luidIdx[m.Name]
		if !ok {
			idx = len(luidIdx)
			luidIdx[m.Name] = idx
		}
		perAdapter[idx] += float64(m.DedicatedUsage)
	}
	for idx, v := range perAdapter {
		add(fmt.Sprintf("gpu.%d.vram.bytes", idx), v, "bytes", "wmi-perf")
	}
	if committed > 0 {
		add("gpu.0.vram.committed.bytes", committed, "bytes", "wmi-perf")
	}
	for _, m := range perf.GPUProc {
		pid := gpuPIDFromInstance(m.Name)
		if pid <= 0 {
			continue
		}
		sm := model.F("gpu.0.vram.process", float64(m.DedicatedUsage), "bytes", "wmi-perf", ts, plat, node)
		sm.Attribution = &model.Attribution{ProcessID: pid}
		out = append(out, sm)
	}
	tSub = time.Now()
	if p.d3dkmtOK { // M8 N2：无适配器有 perf 数据 → 整段跳过（本机驱动无 ADAPTERPERFDATA，实测空转 520ms/tick）
		for _, a := range p.adapters {
			c, ok := p.d3dkmtCache[a.Handle]
			if !ok || time.Since(c.at) > d3dkmtPerfTTL {
				pd, ok2 := d3dkmtPerfData(a.Handle)
				c = d3dkmtCacheEnt{at: time.Now(), pd: pd, ok: ok2}
				p.d3dkmtCache[a.Handle] = c
			}
			if c.ok {
				pd := c.pd
				id := fmt.Sprintf("gpu.%d", a.Idx)
				if pd.Temperature > 0 {
					add(id+".temp_c", float64(pd.Temperature)/10, "C", "d3dkmt")
				}
				if pd.Power > 0 {
					add(id+".power.percent", float64(pd.Power)/10, "%", "d3dkmt")
				}
				if pd.FanRPM > 0 {
					add(id+".fan.rpm", float64(pd.FanRPM), "RPM", "d3dkmt")
				}
				if pd.MemoryFrequency > 0 {
					add(id+".memory.clock_mhz", float64(pd.MemoryFrequency)/1e6, "MHz", "d3dkmt")
				}
			}
		}
	}
	dD3dk = time.Since(tSub)

	// --- LHM（CPU 功耗 / 温度 / 风扇 / 时钟）---
	tSub = time.Now()
	if r, ok := p.lhm.readings(); ok {
		if r.CPUTempOK {
			add("cooling.cpu.temp_c", r.CPUTempC, "C", "lhm")
		}
		if r.CPUWattsOK {
			add("power.cpu.package", r.CPUWatts, "W", "lhm")
			p.pkgW, p.pkgWAt = r.CPUWatts, ts
		}
		if r.GPUWattsOK {
			add("power.gpu.0.watts", r.GPUWatts, "W", "lhm")
		}
		if r.GPUTempOK {
			add("gpu.0.temp_c", r.GPUTempC, "C", "lhm")
		}
		if r.GPUUtilOK {
			add("gpu.0.util.lhm", r.GPUUtilPct, "%", "lhm")
		}
		if r.FanRPMOK {
			add("cooling.fan.gpu.rpm", r.FanRPM, "RPM", "lhm")
		}
		if r.ClockMHzOK {
			add("cpu.total.clock_mhz", r.ClockMHz, "MHz", "lhm")
		}
	}
	dLhm = time.Since(tSub)

	// --- NVML 兜底（有 nvidia-smi 才走）---
	tSub = time.Now()
	if p.nvsmi != "" {
		if rows, ok := gpuSmiRows(p.nvsmi, "name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw"); ok {
			for i, r := range rows {
				if len(r) < 6 {
					continue
				}
				id := fmt.Sprintf("gpu.%d", i)
				f := func(s string) float64 { v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64); return v }
				add(id+".util", f(r[1]), "%", "nvml")
				add(id+".vram.bytes", f(r[2])*1e6, "bytes", "nvml")
				add(id+".vram.total.bytes", f(r[3])*1e6, "bytes", "nvml")
				add(id+".temp_c", f(r[4]), "C", "nvml")
				add("power."+id+".watts", f(r[5]), "W", "nvml")
			}
		}
	}

	// --- 电池（WMI + powercfg + GetSystemPowerStatus）---
	tSub = time.Now()
	if w, _, _, ok := p.wmi.snapshot(); ok {
		if len(w.Batt) > 0 {
			b := w.Batt[0]
			add("battery.capacity.percent_capacity", float64(b.EstChargePercent), "percent_capacity", "wmi")
			if b.DesignVoltageMV > 0 {
				addEst("battery.voltage.volts", float64(b.DesignVoltageMV)/1000, "V", "wmi")
			}
			if st := batteryWinStatus(b.BatteryStatus); st >= 0 {
				add("battery.status", float64(st), "count", "wmi")
			}
		}
		if sps, ok := getSystemPowerStatus(); ok {
			if sps.BatteryLifePct > 0 && sps.BatteryLifePct < 100 {
				add("battery.capacity.percent_capacity.kernel32", float64(sps.BatteryLifePct), "percent_capacity", "kernel32")
			}
			if sps.BatteryLifeTimeS > 0 {
				addEst("battery.time_to_empty.s", float64(sps.BatteryLifeTimeS), "s", "kernel32")
			}
		}
		if _, br, _, ok := p.wmi.snapshot(); ok && br.OK {
			h := br.FullChargeCapacityMWh / br.DesignCapacityMWh * 100
			addEst("battery.health.percent", h, "percent", "powercfg")
		}
	}
	dWmi = time.Since(tSub)
	dSmi = 0 // NVML 段并入上一段计时（本机无 nvidia-smi，恒 0）

	if p.cfg.Debug {
		log.Printf("win collect: pdh=%v snap=%v d3dkmt=%v lhm=%v smi=%v wmi=%v total=%v samples=%d",
			dPdh, dSnap, dD3dk, dLhm, dSmi, dWmi, time.Since(now), len(out))
	}

	p.lastCollect = now
	return out, nil
}

// diskInstanceKey：PhysicalDisk 实例名（"0 C:" / "_Total"）-> 键片段。
func diskInstanceKey(name string) string {
	if name == "_Total" {
		return "total"
	}
	idx := strings.IndexFunc(name, func(r rune) bool { return r < '0' || r > '9' })
	if idx > 0 {
		return name[:idx]
	}
	return sanitizeKeyPart(name)
}

// netInstanceKey：网卡名 -> 小写下划线键片段。
func netInstanceKey(name string) string { return sanitizeKeyPart(name) }

func sanitizeKeyPart(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, strings.ToLower(strings.TrimSpace(name)))
}

// gpuEngineType：从 GPU Engine 实例名取 engtype_（pid_x_luid_..._engtype_3D；类型名可含空格）。
func gpuEngineType(instance string) string {
	i := strings.Index(instance, "engtype_")
	if i < 0 {
		return "other"
	}
	t := instance[i+len("engtype_"):]
	if j := strings.IndexAny(t, "_"); j >= 0 {
		t = t[:j]
	}
	t = sanitizeKeyPart(strings.ReplaceAll(t, " ", ""))
	if t == "" {
		return "other"
	}
	return t
}

// gpuLUIDFromInstance：GPU Adapter Memory 实例名 `luid_0xHHHHHHHH_0xHHHHHHHH_phys_N`。
func gpuLUIDFromInstance(instance string) uint64 {
	if !strings.HasPrefix(instance, "luid_") {
		return 0
	}
	parts := strings.Split(instance, "_")
	if len(parts) < 3 {
		return 0
	}
	hi, err1 := strconv.ParseUint(strings.TrimPrefix(parts[1], "0x"), 16, 32)
	lo, err2 := strconv.ParseUint(strings.TrimPrefix(parts[2], "0x"), 16, 32)
	if err1 != nil || err2 != nil {
		return 0
	}
	return hi<<32 | lo
}

// gpuPIDFromInstance：GPU Process Memory 实例名 `pid_<pid>_luid_...`。
func gpuPIDFromInstance(instance string) int {
	if !strings.HasPrefix(instance, "pid_") {
		return 0
	}
	rest := instance[len("pid_"):]
	if i := strings.Index(rest, "_"); i >= 0 {
		rest = rest[:i]
	}
	pid, _ := strconv.Atoi(rest)
	return pid
}

// batteryWinStatus：Win32_Battery BatteryStatus -> 稳定编码（1 放电 / 2 充电 / 3 满；未知 -1）。
func batteryWinStatus(s int) int {
	switch s {
	case 1, 4, 5, 6, 8, 9, 10, 11:
		return 1
	case 2, 7:
		return 2
	case 3:
		return 3
	}
	return -1
}

func gpuSmiRows(path, fields string) ([][]string, bool) {
	out, err := exec.Command(path, "--query-gpu="+fields, "--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil, false
	}
	rows := [][]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		cols := []string{}
		for _, c := range strings.Split(line, ",") {
			cols = append(cols, strings.TrimSpace(c))
		}
		rows = append(rows, cols)
	}
	return rows, len(rows) > 0
}

// Processes 进程表（CreateToolhelp32Snapshot 取名/父 pid + WMI 流取占用/内存/IO/线程）。
func (p *WindowsProvider) Processes(ctx context.Context) ([]model.ProcessInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	procs := snapshotProcesses()
	if len(procs) == 0 {
		return nil, nil
	}
	byPID := map[int]*model.ProcessInfo{}
	for i := range procs {
		byPID[procs[i].PID] = &procs[i]
	}
	perf := p.perf.snapshot()
	cpuMap := map[int]float64{}
	wsMap := map[int]int64{}
	privMap := map[int]int64{}
	thrMap := map[int]int{}
	for _, pr := range perf.Procs {
		if pr.IDProcess == 0 || pr.Name == "_Total" {
			continue
		}
		pid := int(pr.IDProcess)
		cpuMap[pid] = pr.PercentProcessorTime
		wsMap[pid] = int64(pr.WorkingSet)
		privMap[pid] = int64(pr.PrivateBytes)
		thrMap[pid] = int(pr.ThreadCount)
	}
	out := make([]model.ProcessInfo, 0, len(procs))
	for pid, pi := range byPID {
		pi.CPUUtilPct = cpuMap[pid]
		pi.MemRSSBytes = wsMap[pid]
		pi.MemPSSBytes = privMap[pid] // Windows 无 smaps Pss，用 PrivateBytes（能力清单已标注）
		if t, ok := thrMap[pid]; ok && t > 0 {
			pi.Threads = t
		}
		out = append(out, *pi)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CPUUtilPct != out[j].CPUUtilPct {
			return out[i].CPUUtilPct > out[j].CPUUtilPct
		}
		return out[i].MemRSSBytes > out[j].MemRSSBytes
	})
	if len(out) > 300 {
		out = out[:300]
	}
	p.lastProcs = out
	p.lastProcCPU = cpuMap
	return out, nil
}

// ProcessSamples 每进程归因样本（2.2 / G.2 / §6.11），与 linux 同构。
func (p *WindowsProvider) ProcessSamples(ctx context.Context) ([]model.Sample, error) {
	p.mu.Lock()
	procs := p.lastProcs
	cpu := p.lastProcCPU
	pkgW, pkgWAt := p.pkgW, p.pkgWAt
	perf := p.perf.snapshot()
	p.mu.Unlock()
	if len(procs) == 0 {
		return nil, nil
	}
	ts := time.Now().UnixMilli()
	plat, node := "windows", p.cfg.NodeID
	ioRead := map[int]float64{}
	ioWrite := map[int]float64{}
	for _, pr := range perf.Procs {
		if pr.IDProcess == 0 {
			continue
		}
		ioRead[int(pr.IDProcess)] = pr.IOReadBytesPersec
		ioWrite[int(pr.IDProcess)] = pr.IOWriteBytesPersec
	}
	sumCPU := 0.0
	for _, pr := range procs {
		sumCPU += cpu[pr.PID]
	}
	attr := func(pid int, nm string) *model.Attribution {
		return &model.Attribution{ProcessID: pid, ProcessName: nm}
	}
	out := make([]model.Sample, 0, len(procs)*5)
	for _, pr := range procs {
		if v, ok := cpu[pr.PID]; ok {
			sm := model.F("process.cpu.util", v, "%", "wmi-perf", ts, plat, node)
			sm.Attribution = attr(pr.PID, pr.Name)
			out = append(out, sm)
		}
		if pr.MemRSSBytes > 0 {
			sm := model.F("process.mem.rss", float64(pr.MemRSSBytes), "bytes", "wmi-perf", ts, plat, node)
			sm.Attribution = attr(pr.PID, pr.Name)
			out = append(out, sm)
		}
		if pr.MemPSSBytes > 0 {
			sm := model.F("process.mem.pss", float64(pr.MemPSSBytes), "bytes", "wmi-perf", ts, plat, node)
			sm.Attribution = attr(pr.PID, pr.Name)
			out = append(out, sm)
		}
		if v := ioRead[pr.PID]; v > 0 {
			sm := model.F("process.io.read.bps", v, "bps", "wmi-perf", ts, plat, node)
			sm.Attribution = attr(pr.PID, pr.Name)
			out = append(out, sm)
		}
		if v := ioWrite[pr.PID]; v > 0 {
			sm := model.F("process.io.write.bps", v, "bps", "wmi-perf", ts, plat, node)
			sm.Attribution = attr(pr.PID, pr.Name)
			out = append(out, sm)
		}
		w := 0.0
		if pkgW > 0 && ts-pkgWAt < 10000 && sumCPU > 0 {
			w = pkgW * cpu[pr.PID] / sumCPU
		} else {
			w = cpu[pr.PID] / 100 * 7 // 无 LHM：单核 ~7W 假设，estimate=true 如实标注
		}
		if w > 0 {
			sm := model.F("power.process.estimate", w, "W", "estimated", ts, plat, node)
			sm.Estimate = true
			sm.Attribution = attr(pr.PID, pr.Name)
			out = append(out, sm)
		}
	}
	return out, nil
}

func (p *WindowsProvider) Capabilities() []model.CapabilityEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	// 能力随运行时状态变化（WMI 性能流首帧 / LHM 在位 / D3DKMT 探针），每次重建如实回报
	return p.buildCaps()
}
