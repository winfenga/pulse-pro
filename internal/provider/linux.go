package provider

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"pulsepro/internal/model"
)

// LinuxNativeProvider：/proc、/sys、hwmon、powercap、PSI（SRS 2.1 / 附录 C.3）。
// WSL2 下 hwmon/RAPL/电池通常缺失 → 能力清单标 unavailable，禁止补 0（附录 D.3）。
type LinuxProvider struct {
	cfg            Config
	mu             sync.Mutex
	start          time.Time
	prev           map[string][2]uint64 // cpu busy/total；disk reads/writes；net rx/tx；rapl energyUJ/ts
	procPrev       map[int][3]uint64    // pid -> {utime+stime, ticksAt, _}
	ioPrev         map[int][2]uint64    // pid -> {rchar, wchar}（/proc/pid/io 累计 -> 速率差分）
	lastTotalDelta uint64
	lastProcTime   int64
	lastCollect    time.Time
	ncpu           int
	caps           []model.CapabilityEntry
	hwmons         []hwmonInput // 启动时扫描好的传感器读数路径
	rapls          []string
	bats           []string
	batDir         string            // /sys/class/power_supply/BAT0（多键电池，2.1）
	nvmeModel      map[string]string // 设备名 -> 型号（NVMe / NVMe 温度与 SMART 语境，2.1）
	gpus           []gpuSysInput     // libdrm/amdgpu/i915 sysfs GPU 读数（附录 D.3 / E.1）
	nvsmi          string            // nvidia-smi 路径（WSL 专用 /usr/lib/wsl/lib/nvidia-smi，附录 D.3）
	lastProcs      []model.ProcessInfo
	lastProcCPU    map[int]float64
	pssCache       map[int]procSlow // M8 N2：慢变进程信息缓存（smaps_rollup/cmdline，pssRefreshMs 刷新）
	pkgW           float64          // 最近一次 RAPL 整机功耗（每进程能耗归因模型用，E.5）
	pkgWAt         int64
	traceDir       string    // tracefs 根（M6 eBPF 探测：/sys/kernel/tracing 或 debugfs）
	ctxtLast       int64     // 上次 /proc/stat ctxt 值（N20：sched_switch 计数差分基线）
	ctxtAt         time.Time // 上次 ctxt 采样时刻
	schedRate      float64   // 最近一次 sched_switch 每秒率（eBpfRate 用）
}

// pssRefreshMs M8 N2：cmdline/smaps_rollup 是贵读且变化慢（PSS 分钟级漂移、cmdline 进程生命周期内静态），
// 每 10s 刷新一次、其间复用 —— 每拍贵读次数 ~10x 降（linux provider ~95% CPU 的主要来源之一）。
const pssRefreshMs = 10000

// procSlow 进程慢变信息缓存条目。
type procSlow struct {
	pss int64
	cmd string
	at  int64
}

type gpuSysInput struct {
	dir  string // /sys/class/drm/card0/device
	idx  int
	name string
}

type hwmonInput struct {
	path  string
	key   string
	unit  string
	scale float64
	label string
}

func NewLinuxProvider(cfg Config) *LinuxProvider {
	return &LinuxProvider{cfg: cfg, prev: map[string][2]uint64{}, procPrev: map[int][3]uint64{},
		ioPrev: map[int][2]uint64{}, ncpu: runtime.NumCPU(),
		nvmeModel: map[string]string{}, lastProcCPU: map[int]float64{},
		pssCache: map[int]procSlow{}}
}

func (p *LinuxProvider) Name() string     { return "linux" }
func (p *LinuxProvider) Platform() string { return "linux" }

func readFirstFloat(path string) (float64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func (p *LinuxProvider) Start(ctx context.Context) error {
	p.start = time.Now()
	p.lastCollect = time.Now()
	// hwmon 扫描（附录 C.3：temp*_input / fan*_input / in*_input）
	if dirs, _ := filepath.Glob("/sys/class/hwmon/hwmon*"); true {
		for _, d := range dirs {
			chip := "hwmon"
			if nb, err := os.ReadFile(filepath.Join(d, "name")); err == nil {
				chip = strings.TrimSpace(string(nb))
			}
			entries, _ := os.ReadDir(d)
			for _, e := range entries {
				n := e.Name()
				base := strings.TrimSuffix(n, "_input")
				if !strings.HasSuffix(n, "_input") {
					continue
				}
				label := ""
				if lb, err := os.ReadFile(filepath.Join(d, base+"_label")); err == nil {
					label = strings.TrimSpace(string(lb))
				}
				var key, unit string
				var scale float64
				switch {
				case strings.HasPrefix(base, "temp"):
					key, unit, scale = "cooling.temp."+chip+"."+strings.TrimPrefix(base, "temp")+".temp_c", "C", 1000
				case strings.HasPrefix(base, "fan"):
					key, unit, scale = "cooling.fan."+chip+"."+strings.TrimPrefix(base, "fan")+".rpm", "RPM", 1
				case strings.HasPrefix(base, "in"):
					key, unit, scale = "cooling.volt."+chip+"."+strings.TrimPrefix(base, "in")+".volts", "V", 1000
				default:
					continue
				}
				p.hwmons = append(p.hwmons, hwmonInput{filepath.Join(d, n), key, unit, scale, label})
			}
		}
	}
	p.rapls, _ = filepath.Glob("/sys/class/powercap/intel-rapl*/energy_uj")
	p.bats, _ = filepath.Glob("/sys/class/power_supply/BAT*/capacity")
	if bd, _ := filepath.Glob("/sys/class/power_supply/BAT*"); len(bd) > 0 {
		p.batDir = bd[0]
	}
	// NVMe 型号（/sys/class/nvme/nvme*/model）：NVMe 温度走 hwmon（name=nvme），IO 走 /proc/diskstats
	for _, d := range mustGlob("/sys/class/nvme/nvme*") {
		dev := filepath.Base(d)
		if b, err := os.ReadFile(filepath.Join(d, "model")); err == nil {
			p.nvmeModel[dev] = strings.TrimSpace(string(b))
		}
	}
	// GPU：优先 libdrm sysfs（amdgpu/i915 暴露 gpu_busy_percent 与 mem_info_vram_*），
	// NVIDIA 走 nvidia-smi（WSL 专用路径见附录 D.3）。
	for _, d := range mustGlob("/sys/class/drm/card[0-9]*") {
		dev := filepath.Join(d, "device")
		if _, err := os.Stat(filepath.Join(dev, "gpu_busy_percent")); err != nil {
			continue
		}
		idx := 0
		fmt.Sscanf(filepath.Base(d), "card%d", &idx)
		nm := ""
		if b, err := os.ReadFile(filepath.Join(dev, "uevent")); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				if strings.HasPrefix(line, "DRIVER=") {
					nm = strings.TrimPrefix(line, "DRIVER=")
				}
			}
		}
		p.gpus = append(p.gpus, gpuSysInput{dir: dev, idx: idx, name: nm})
	}
	for _, c := range []string{"nvidia-smi", "/usr/lib/wsl/lib/nvidia-smi", "/usr/bin/nvidia-smi"} {
		if path, err := exec.LookPath(c); err == nil {
			p.nvsmi = path
			break
		}
	}
	p.probeTracefs(ctx)
	p.caps = p.buildCaps()
	return nil
}

// probeTracefs（M6 / 附录 D.3）：tracefs 可用性探测（能力清单 ebpf.tracepoints 用）。
// attach 类 eBPF 在 WSL2 不可用（CONFIG_BPF_LSM 等限制），tracefs 是诚实的等价下钻入口。
// N20：sched_switch 计数改 /proc/stat ctxt 差分 —— 原 trace_pipe 扫描 goroutine 常驻烧 ~1 核
// （107k 上下文切换/s 时实测 161%，5 章 <2% 口径超标），ctxt 差分为零后台成本。
func (p *LinuxProvider) probeTracefs(ctx context.Context) {
	for _, d := range []string{"/sys/kernel/tracing", "/sys/kernel/debug/tracing"} {
		if _, err := os.Stat(filepath.Join(d, "events/sched/sched_switch/enable")); err == nil {
			p.traceDir = d
			break
		}
	}
}

func mustGlob(pat string) []string {
	g, _ := filepath.Glob(pat)
	return g
}

// gpuSmiQuery 用 nvidia-smi 取 GPU 读数（无 nvidia-smi 时返回 false，不补 0）。
func (p *LinuxProvider) gpuSmiQuery(fields string) ([][]string, bool) {
	if p.nvsmi == "" {
		return nil, false
	}
	out, err := exec.Command(p.nvsmi, "--query-gpu="+fields, "--format=csv,noheader,nounits").Output()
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

func (p *LinuxProvider) Stop() error { return nil }

func (p *LinuxProvider) buildCaps() []model.CapabilityEntry {
	caps := []model.CapabilityEntry{}
	add := func(key string, support string, interval int, attr bool, ctrl bool, src, note string) {
		caps = append(caps, model.CapabilityEntry{MetricKey: key, Support: support,
			DefaultIntervalMs: interval, ProcessAttributable: attr, Controllable: ctrl, Source: src, Note: note})
	}
	add("cpu.total.util", model.Supported, 1000, false, false, "proc", "")
	// 每核
	if b, err := os.ReadFile("/proc/stat"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "cpu") && len(line) > 4 && line[3] >= '0' && line[3] <= '9' {
				// 键取 f[0]（"cpuN"）的序号位；line[3:] 会把整行余数带进键名（SRS 核对发现）
				add("cpu.core"+strings.Fields(line)[0][3:]+".util", model.Supported, 1000, false, false, "proc", "")
			}
		}
	}
	add("memory.total.bytes", model.Supported, 1000, false, false, "proc", "")
	add("memory.used.bytes", model.Supported, 1000, true, false, "proc", "每进程 RSS 见 /api/v1/processes")
	add("memory.used.percent", model.Supported, 1000, false, false, "proc", "")
	add("system.load1", model.Supported, 1000, false, false, "proc", "")
	add("system.uptime_s", model.Supported, 5000, false, false, "proc", "")
	add("system.process.count", model.Supported, 5000, false, false, "proc", "")
	add("psi.cpu.some", model.Supported, 1000, false, false, "proc", "/proc/pressure/cpu avg10")
	// 磁盘/网卡（运行时枚举，这里登记通用键）
	add("disk.<dev>.read.bps", model.Supported, 1000, true, false, "proc", "/proc/diskstats")
	add("disk.<dev>.write.bps", model.Supported, 1000, true, false, "proc", "/proc/diskstats")
	add("disk.<dev>.read.iops", model.Supported, 1000, true, false, "proc", "/proc/diskstats 完成数差分（M2）")
	add("disk.<dev>.write.iops", model.Supported, 1000, true, false, "proc", "/proc/diskstats 完成数差分（M2）")
	add("net.<iface>.rx.bps", model.Supported, 1000, true, false, "proc", "/proc/net/dev")
	add("net.<iface>.tx.bps", model.Supported, 1000, true, false, "proc", "/proc/net/dev")
	// 每进程归因（2.2 多维占用 / M2 堆叠归因）
	add("process.cpu.util", model.Supported, 1000, true, false, "proc", "每进程 CPU 占用，attribution.processId")
	add("process.mem.rss", model.Supported, 1000, true, false, "proc", "每进程 RSS")
	add("process.mem.pss", model.Partial, 1000, true, false, "proc", "/proc/pid/smaps_rollup Pss（需权限，缺则 unavailable）")
	add("process.io.read.bps", model.Supported, 1000, true, false, "proc", "/proc/pid/io rchar 差分")
	add("process.io.write.bps", model.Supported, 1000, true, false, "proc", "/proc/pid/io wchar 差分")
	// 条件项
	if len(p.rapls) > 0 {
		add("power.cpu.package", model.Partial, 1000, false, true, "rapl", "energy_uj 差分估算")
	} else {
		add("power.cpu.package", model.Unsupported, 1000, false, false, "rapl", "WSL2/容器无 powercap（附录 D.3）")
	}
	if len(p.hwmons) > 0 {
		add("cooling.temp.*", model.Supported, 1000, false, false, "hwmon", "")
		add("cooling.fan.*", model.Supported, 1000, false, true, "hwmon", "")
	} else {
		add("cooling.temp.*", model.Unsupported, 1000, false, false, "hwmon", "无物理热传感器（WSL2 常见）")
		add("cooling.fan.*", model.Unsupported, 1000, false, false, "hwmon", "无物理热传感器（WSL2 常见）")
	}
	if len(p.bats) > 0 {
		add("battery.capacity.percent_capacity", model.Supported, 5000, false, false, "power_supply", "")
		add("battery.voltage.volts", model.Supported, 5000, false, false, "power_supply", "voltage_now µV")
		add("battery.power.watts", model.Partial, 5000, false, false, "power_supply", "power_now / current_now×voltage_now")
		add("battery.time_to_empty.s", model.Partial, 5000, false, false, "power_supply", "charge_now / power_now 估算")
		add("battery.health.percent", model.Partial, 5000, false, false, "power_supply", "charge_full / design 比值，estimate=true")
		add("battery.status", model.Supported, 5000, false, false, "power_supply", "Charging / Discharging / Full 原样透传")
	} else {
		for _, k := range []string{"battery.capacity.percent_capacity", "battery.voltage.volts",
			"battery.power.watts", "battery.time_to_empty.s", "battery.health.percent", "battery.status"} {
			add(k, model.Unsupported, 5000, false, false, "power_supply", "无电池设备")
		}
	}
	// NVMe（2.1）：型号在能力清单注记；温度走 hwmon name=nvme，IO/IOPS 走 /proc/diskstats
	if len(p.nvmeModel) > 0 {
		devs := make([]string, 0, len(p.nvmeModel))
		for d := range p.nvmeModel {
			devs = append(devs, d)
		}
		sort.Strings(devs)
		add("disk.nvme.model", model.Supported, 30000, false, false, "sysfs",
			"/sys/class/nvme 型号："+strings.Join(devs, ","))
	} else {
		add("disk.nvme.model", model.Unsupported, 30000, false, false, "sysfs", "无 NVMe 设备（WSL2 常见，附录 D.3）")
	}
	// GPU（M2）：libdrm sysfs 与 nvidia-smi 两条路；都无则 unsupported（不补 0）
	gpuSrc := "nvml"
	if len(p.gpus) > 0 {
		gpuSrc = "libdrm"
	}
	nGPU := len(p.gpus)
	if nGPU == 0 {
		nGPU = 1 // 至少登记 gpu.0，缺失时前端显示「不可用」
	}
	for i := 0; i < nGPU; i++ {
		id := fmt.Sprintf("gpu.%d", i)
		sup, note := model.Unsupported, "无 GPU 读数源（libdrm sysfs 与 nvidia-smi 均缺）"
		if len(p.gpus) > 0 {
			sup, note = model.Supported, "libdrm gpu_busy_percent + mem_info_vram_*"
		} else if p.nvsmi != "" {
			sup, note = model.Partial, "nvidia-smi 查询（WSL 下 NVML 查询受限，附录 D.3）"
		}
		add(id+".util", sup, 1000, true, false, gpuSrc, note)
		add(id+".vram.bytes", sup, 1000, true, false, gpuSrc, note)
		add(id+".vram.total.bytes", sup, 5000, false, false, gpuSrc, note)
		add(id+".temp_c", sup, 1000, false, false, gpuSrc, note)
		add("power."+id+".watts", sup, 1000, true, false, gpuSrc, note)
	}
	add("gpu.0.vram.process", model.Partial, 1000, true, false, gpuSrc, "nvidia-smi query-compute-apps（无则 unavailable）")
	add("power.process.estimate", model.Partial, 1000, true, false, "estimated",
		"每进程能耗归因：CPU 占用 × 功耗模型，estimate=true（E.5）")
	// M6 eBPF 下钻（附录 D.3 语义：逐项探测、缺失如实）
	bpfOK := bpfSyscallPresent() // BPF_PROG_GET_NEXT_ID 探针（平台分支见 bpf_syscall_*.go）
	if bpfOK {
		add("ebpf.syscall", model.Supported, 5000, false, false, "bpf(2)", "bpf syscall 在位（map/prog/ring 通路）")
	} else {
		add("ebpf.syscall", model.Unsupported, 5000, false, false, "bpf(2)", "内核未提供 bpf syscall")
	}
	if _, err := os.Stat("/sys/kernel/btf/vmlinux"); err == nil {
		add("ebpf.btf", model.Supported, 30000, false, false, "btf", "vmlinux BTF 在位（CO-RE 类型信息）")
	} else {
		add("ebpf.btf", model.Unsupported, 30000, false, false, "btf", "无 vmlinux BTF")
	}
	if p.traceDir != "" {
		add("ebpf.tracepoints", model.Supported, 1000, false, false, "tracefs",
			"tracefs 在位（sched_switch 计数已改 /proc/stat ctxt 差分，N20；attach 类 eBPF 需自编译内核，附录 D.3）")
	} else {
		add("ebpf.tracepoints", model.Unsupported, 1000, false, false, "tracefs", "无 tracefs")
	}
	return caps
}

// cpuStat 解析 /proc/stat 首行与每核行 -> key -> {busy,total}；
// 顺带解析末尾 ctxt 行（总上下文切换数，N20：sched_switch 计数源）。
func cpuStat() (map[string][2]uint64, int64, bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return nil, 0, false
	}
	defer f.Close()
	out := map[string][2]uint64{}
	ctxt := int64(-1)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "ctxt ") {
			if v, err := strconv.ParseInt(strings.TrimSpace(line[5:]), 10, 64); err == nil {
				ctxt = v
			}
			continue
		}
		if !strings.HasPrefix(line, "cpu") {
			continue
		}
		fld := strings.Fields(line)
		if len(fld) < 8 {
			continue
		}
		var vals [8]uint64
		ok := true
		for i := 1; i <= 7 && i < len(fld); i++ {
			vals[i], _ = strconv.ParseUint(fld[i], 10, 64)
		}
		_ = ok
		idle := vals[4] // idle
		if len(fld) > 5 {
			iow, _ := strconv.ParseUint(fld[5], 10, 64)
			idle += iow
		}
		total := uint64(0)
		for i := 1; i <= 7; i++ {
			total += vals[i]
		}
		if len(fld) > 8 { // steal 等更高位
			for i := 8; i < len(fld); i++ {
				v, _ := strconv.ParseUint(fld[i], 10, 64)
				total += v
			}
		}
		busy := total - idle
		key := fld[0]
		out[key] = [2]uint64{busy, total}
	}
	return out, ctxt, ctxt >= 0
}

func (p *LinuxProvider) Collect(ctx context.Context) ([]model.Sample, error) {
	now := time.Now()
	ts := now.UnixMilli()
	plat, node := "linux", p.cfg.NodeID
	var out []model.Sample
	p.mu.Lock()
	defer p.mu.Unlock()

	// --- CPU ---
	cur, ctxtV, ctxtOK := cpuStat()
	for key, bt := range cur {
		prev, has := p.prev["cpu:"+key]
		p.prev["cpu:"+key] = bt
		if !has || bt[1] <= prev[1] {
			continue
		}
		dBusy, dTotal := bt[0]-prev[0], bt[1]-prev[1]
		if key == "cpu" {
			p.lastTotalDelta = dTotal
			p.lastProcTime = now.UnixMilli()
		}
		// G.2 命名：<domain>.<subject>[.<qualifier>].<measure>
		mkey := key + ".util"
		if key == "cpu" {
			mkey = "cpu.total.util"
		} else if strings.HasPrefix(key, "cpu") && len(key) > 3 {
			mkey = "cpu.core" + key[3:] + ".util"
		}
		out = append(out, model.F(mkey, float64(dBusy)/float64(dTotal)*100, "%", "proc", ts, plat, node))
	}
	// N20：sched_switch 计数 = /proc/stat ctxt 差分（原 tracefs trace_pipe 常驻扫描已废，见 probeTracefs）
	if ctxtOK {
		if p.ctxtLast > 0 && now.After(p.ctxtAt) {
			if rate := float64(ctxtV-p.ctxtLast) / now.Sub(p.ctxtAt).Seconds(); rate > 0 {
				p.schedRate = rate
				out = append(out, model.F("ebpf.sched_switch.per_s", rate, "count/s", "proc", ts, plat, node))
			}
		}
		p.ctxtLast, p.ctxtAt = ctxtV, now
	}

	// --- 内存 ---
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		var totalK, availK float64
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				switch f[0] {
				case "MemTotal:":
					totalK, _ = strconv.ParseFloat(f[1], 64)
				case "MemAvailable:":
					availK, _ = strconv.ParseFloat(f[1], 64)
				}
			}
		}
		usedK := totalK - availK
		out = append(out,
			model.F("memory.total.bytes", totalK*1024, "bytes", "proc", ts, plat, node),
			model.F("memory.used.bytes", usedK*1024, "bytes", "proc", ts, plat, node),
			model.F("memory.used.percent", usedK/totalK*100, "%", "proc", ts, plat, node))
	}

	// --- 负载 / 运行时间 / 进程数 ---
	if v, ok := readFirstFloat("/proc/loadavg"); ok {
		out = append(out, model.F("system.load1", v, "count", "proc", ts, plat, node))
	}
	if v, ok := readFirstFloat("/proc/uptime"); ok {
		out = append(out, model.F("system.uptime_s", v, "s", "proc", ts, plat, node))
	}
	if ents, err := os.ReadDir("/proc"); err == nil {
		n := 0
		for _, e := range ents {
			if e.IsDir() {
				if _, err := strconv.Atoi(e.Name()); err == nil {
					n++
				}
			}
		}
		out = append(out, model.F("system.process.count", float64(n), "count", "proc", ts, plat, node))
	}

	// --- PSI ---
	if b, err := os.ReadFile("/proc/pressure/cpu"); err == nil {
		for _, f := range strings.Fields(string(b)) {
			if strings.HasPrefix(f, "avg10=") {
				if v, err := strconv.ParseFloat(strings.TrimPrefix(f, "avg10="), 64); err == nil {
					out = append(out, model.F("psi.cpu.some", v, "%", "proc", ts, plat, node))
				}
			}
		}
	}

	// --- 磁盘（sector/完成数差分 -> bps + iops，墙钟计时）---
	elapsed := now.Sub(p.lastCollect).Seconds()
	if elapsed <= 0 {
		elapsed = 1
	}
	if f, err := os.Open("/proc/diskstats"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fld := strings.Fields(sc.Text())
			if len(fld) < 10 {
				continue
			}
			name := fld[2]
			if !isRealDisk(name) {
				continue
			}
			rsec, _ := strconv.ParseUint(fld[5], 10, 64)
			wsec, _ := strconv.ParseUint(fld[9], 10, 64)
			rreq, _ := strconv.ParseUint(fld[3], 10, 64) // 读完成数 -> IOPS
			wreq, _ := strconv.ParseUint(fld[7], 10, 64) // 写完成数 -> IOPS
			pk := "dsec:" + name
			prev, has := p.prev[pk]
			p.prev[pk] = [2]uint64{rsec, wsec}
			pkI := "dreq:" + name
			prevI, hasI := p.prev[pkI]
			p.prev[pkI] = [2]uint64{rreq, wreq}
			if has {
				out = append(out,
					model.F("disk."+name+".read.bps", float64(rsec-prev[0])*512/elapsed, "bps", "proc", ts, plat, node),
					model.F("disk."+name+".write.bps", float64(wsec-prev[1])*512/elapsed, "bps", "proc", ts, plat, node))
			}
			if hasI {
				out = append(out,
					model.F("disk."+name+".read.iops", float64(rreq-prevI[0])/elapsed, "iops", "proc", ts, plat, node),
					model.F("disk."+name+".write.iops", float64(wreq-prevI[1])/elapsed, "iops", "proc", ts, plat, node))
			}
		}
		f.Close()
	}

	// --- 网络（bytes 差分 -> bps）---
	if f, err := os.Open("/proc/net/dev"); err == nil {
		sc := bufio.NewScanner(f)
		first := true
		for sc.Scan() {
			line := sc.Text()
			if first {
				first = false
				continue
			}
			if !strings.Contains(line, ":") {
				continue
			}
			colon := strings.Index(line, ":")
			name := strings.TrimSpace(line[:colon])
			if name == "lo" || name == "" {
				continue
			}
			fld := strings.Fields(line[colon+1:])
			if len(fld) < 16 {
				continue
			}
			rx, _ := strconv.ParseUint(fld[0], 10, 64)
			tx, _ := strconv.ParseUint(fld[8], 10, 64)
			pk := "net:" + name
			prev, has := p.prev[pk]
			p.prev[pk] = [2]uint64{rx, tx}
			if has {
				out = append(out,
					model.F("net."+name+".rx.bps", float64(rx-prev[0])/elapsed, "bps", "proc", ts, plat, node),
					model.F("net."+name+".tx.bps", float64(tx-prev[1])/elapsed, "bps", "proc", ts, plat, node))
			}
		}
		f.Close()
	}

	// --- hwmon 温度/风扇/电压 ---
	for _, h := range p.hwmons {
		if v, ok := readFirstFloat(h.path); ok {
			out = append(out, model.F(h.key, v/h.scale, h.unit, "hwmon", ts, plat, node))
		}
	}

	// --- RAPL 功耗（energy_uj 差分）---
	for _, path := range p.rapls {
		v, ok := readFirstFloat(path)
		if !ok {
			continue
		}
		uj := uint64(v)
		pk := "rapl:" + path
		prev, has := p.prev[pk]
		p.prev[pk] = [2]uint64{uj, uint64(ts)}
		if has && ts > int64(prev[1]) {
			watts := float64(uj-prev[0]) / 1e6 / (float64(ts-int64(prev[1])) / 1000)
			out = append(out, model.F("power.cpu.package", watts, "W", "rapl", ts, plat, node))
			p.pkgW, p.pkgWAt = watts, ts // 每进程能耗归因模型用（E.5）
		}
	}

	// --- 电池（2.1：容量/电压/功率/剩余时间/健康度/状态；UPower 不可读时只用 power_supply）---
	if p.batDir != "" {
		if ents, err := os.ReadDir(p.batDir); err == nil {
			names := map[string]string{}
			for _, e := range ents {
				names[e.Name()] = e.Name()
			}
			num := func(f string) (float64, bool) { return readFirstFloat(filepath.Join(p.batDir, f)) }
			if v, ok := num("capacity"); ok {
				out = append(out, model.F("battery.capacity.percent_capacity", v, "percent_capacity", "power_supply", ts, plat, node))
			}
			if v, ok := num("voltage_now"); ok {
				out = append(out, model.F("battery.voltage.volts", v/1e6, "V", "power_supply", ts, plat, node))
			}
			var uA, vNow, powerW float64
			if v, ok := num("current_now"); ok {
				uA = v
			}
			if v, ok := num("voltage_now"); ok {
				vNow = v / 1e6
			}
			if v, ok := num("power_now"); ok {
				powerW = v / 1e6 // µW -> W
			} else if uA != 0 && vNow != 0 {
				powerW = uA / 1e6 * vNow // 无 power_now 时用电流×电压估算
			}
			if powerW != 0 {
				sm := model.F("battery.power.watts", powerW, "W", "power_supply", ts, plat, node)
				if _, ok := num("power_now"); !ok {
					sm.Estimate = true // 电流×电压推得，如实标注（G.2）
				}
				out = append(out, sm)
				if chargeWh, ok := num("charge_now"); ok && powerW > 0 {
					// charge_now 单位 µAh -> Wh
					secs := (chargeWh / 1e6) / powerW * 3600
					out = append(out, model.F("battery.time_to_empty.s", secs, "s", "power_supply", ts, plat, node))
				}
			}
			if full, ok1 := num("charge_full"); ok1 {
				if design, ok2 := num("charge_full_design"); ok2 && design > 0 {
					h := model.F("battery.health.percent", full/design*100, "percent", "power_supply", ts, plat, node)
					h.Estimate = true // 比值推算，非原厂报告
					out = append(out, h)
				}
			}
			if b, err := os.ReadFile(filepath.Join(p.batDir, "status")); err == nil {
				st := strings.TrimSpace(string(b))
				if v := batteryStatusCode(st); v >= 0 {
					out = append(out, model.F("battery.status", float64(v), "count", "power_supply", ts, plat, node))
				}
			}
			_ = names
		}
	}

	// --- GPU（M2）：libdrm sysfs 优先，nvidia-smi 兜底（附录 D.3）---
	for _, g := range p.gpus {
		id := fmt.Sprintf("gpu.%d", g.idx)
		if v, ok := readFirstFloat(filepath.Join(g.dir, "gpu_busy_percent")); ok {
			out = append(out, model.F(id+".util", v, "%", "libdrm", ts, plat, node))
		}
		if v, ok := readFirstFloat(filepath.Join(g.dir, "mem_info_vram_used")); ok {
			out = append(out, model.F(id+".vram.bytes", v, "bytes", "libdrm", ts, plat, node))
		}
		if v, ok := readFirstFloat(filepath.Join(g.dir, "mem_info_vram_total")); ok {
			out = append(out, model.F(id+".vram.total.bytes", v, "bytes", "libdrm", ts, plat, node))
		}
	}
	if p.nvsmi != "" {
		rows, ok := p.gpuSmiQuery("name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw")
		for i, r := range rows {
			if !ok || len(r) < 6 {
				continue
			}
			id := fmt.Sprintf("gpu.%d", i)
			f := func(s string) float64 { v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64); return v }
			out = append(out,
				model.F(id+".util", f(r[1]), "%", "nvml", ts, plat, node),
				model.F(id+".vram.bytes", f(r[2])*1e6, "bytes", "nvml", ts, plat, node),
				model.F(id+".vram.total.bytes", f(r[3])*1e6, "bytes", "nvml", ts, plat, node),
				model.F(id+".temp_c", f(r[4]), "C", "nvml", ts, plat, node),
				model.F("power."+id+".watts", f(r[5]), "W", "nvml", ts, plat, node))
		}
		// 每进程显存（2.2 / G.2 gpu.0.vram.process）
		if rows2, ok2 := p.gpuSmiCompute(); ok2 {
			for _, r := range rows2 {
				if len(r) < 2 {
					continue
				}
				pid, _ := strconv.Atoi(strings.TrimSpace(r[0]))
				sm := model.F("gpu.0.vram.process", f0(r[1])*1e6, "bytes", "nvml", ts, plat, node)
				sm.Attribution = &model.Attribution{ProcessID: pid}
				out = append(out, sm)
			}
		}
	}

	p.lastCollect = now
	return out, nil
}

// eBpfRate 返回最近一次 sched_switch 每秒率（/proc/stat ctxt 差分，N20；未采过时 0）。
func (p *LinuxProvider) eBpfRate() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.schedRate
}

// batteryStatusCode 状态字符串 -> 稳定编码（0=未知 1=放电 2=充电 3=满）；未知不补 0。
func batteryStatusCode(s string) int {
	switch s {
	case "Discharging":
		return 1
	case "Charging":
		return 2
	case "Full":
		return 3
	}
	return -1
}

// gpuSmiCompute 每进程显存（nvidia-smi query-compute-apps=pid,used_memory）。
func (p *LinuxProvider) gpuSmiCompute() ([][]string, bool) {
	if p.nvsmi == "" {
		return nil, false
	}
	out, err := exec.Command(p.nvsmi, "--query-compute-apps=pid,used_memory", "--format=csv,noheader,nounits").Output()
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

func f0(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

func isRealDisk(name string) bool {
	for _, p := range []string{"sd", "vd", "xvd", "nvme", "mmcblk", "hd"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func (p *LinuxProvider) Processes(ctx context.Context) ([]model.ProcessInfo, error) {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []model.ProcessInfo
	newPrev := map[int][3]uint64{}
	newIO := map[int][2]uint64{}
	cpuByPid := map[int]float64{}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		s := string(b)
		lp := strings.LastIndex(s, ")")
		op := strings.Index(s, "(")
		if lp < 0 || op < 0 || op > lp || lp+2 >= len(s) {
			continue
		}
		name := s[op+1 : lp]
		fld := strings.Fields(s[lp+2:])
		if len(fld) < 22 {
			continue
		}
		utime, _ := strconv.ParseUint(fld[11], 10, 64)
		stime, _ := strconv.ParseUint(fld[12], 10, 64)
		rssPages, _ := strconv.ParseUint(fld[21], 10, 64) // 21=rss（20 是 vsize）
		ppid, _ := strconv.Atoi(fld[1])
		threads, _ := strconv.Atoi(fld[17])
		ticks := utime + stime
		newPrev[pid] = [3]uint64{ticks, uint64(now), 0}
		old, has := p.procPrev[pid]
		// §6.8 修复：CPU% 用「该进程两次采样之间的真实墙钟间隔」（old[1] 为上一拍时刻），
		// 不再借用整机节拍 lastProcTime —— Collect 会改写它，导致 elapsed≈0 被兜底成 1s → 启动瞬态 >100。
		var cpu float64
		if has && ticks >= old[0] && old[1] > 0 && now > int64(old[1]) {
			el := float64(now-int64(old[1])) / 1000
			if el >= 0.05 {
				cpu = float64(ticks-old[0]) / el / float64(p.ncpu) // ticks/100=核秒 → 占全系统 %
				if cpu > float64(p.ncpu)*100 {
					cpu = float64(p.ncpu) * 100
				}
			}
		}
		cpuByPid[pid] = cpu
		// M8 N2：cmdline/smaps_rollup 贵读且慢变 → pssRefreshMs 刷新、其间复用缓存
		slow, hasSlow := p.pssCache[pid]
		if !hasSlow || now-int64(slow.at) >= pssRefreshMs {
			var si procSlow
			si.at = now
			if cb, err := os.ReadFile("/proc/" + e.Name() + "/cmdline"); err == nil {
				si.cmd = strings.ReplaceAll(string(cb), "\x00", " ")
				if len(si.cmd) > 120 {
					si.cmd = si.cmd[:120]
				}
			}
			// PSS（smaps_rollup 的 Pss 行，单位 kB）；无权限/内核不支持则留 0（不补 0，能力清单标 partial）
			if ib, err := os.ReadFile("/proc/" + e.Name() + "/smaps_rollup"); err == nil {
				for _, line := range strings.Split(string(ib), "\n") {
					if strings.HasPrefix(line, "Pss:") {
						f := strings.Fields(line)
						if len(f) >= 2 {
							kb, _ := strconv.ParseFloat(f[1], 64)
							si.pss = int64(kb * 1024)
						}
						break
					}
				}
			}
			p.pssCache[pid] = si
			slow = si
		}
		pi := model.ProcessInfo{PID: pid, Name: name, PPID: ppid,
			CPUUtilPct: cpu, MemRSSBytes: int64(rssPages) * 4096,
			Threads: threads, Cmdline: slow.cmd, MemPSSBytes: slow.pss}
		// IO 累计字节（rchar / wchar）；速率差分在 ProcessSamples 里算
		if ib, err := os.ReadFile("/proc/" + e.Name() + "/io"); err == nil {
			var rchar, wchar uint64
			for _, line := range strings.Split(string(ib), "\n") {
				f := strings.Fields(line)
				if len(f) < 2 {
					continue
				}
				switch f[0] {
				case "rchar:":
					rchar, _ = strconv.ParseUint(strings.TrimSuffix(f[1], ":"), 10, 64)
				case "wchar:":
					wchar, _ = strconv.ParseUint(strings.TrimSuffix(f[1], ":"), 10, 64)
				}
			}
			pi.IOResBytes, pi.IOWrBytes = int64(rchar), int64(wchar)
			newIO[pid] = [2]uint64{rchar, wchar}
		}
		out = append(out, pi)
	}
	// M8 N2：pssCache 随 pid churn 清理（死 pid 不留条目）
	for pid := range p.pssCache {
		if _, ok := newPrev[pid]; !ok {
			delete(p.pssCache, pid)
		}
	}
	p.procPrev = newPrev
	p.ioPrev = newIO
	p.lastProcs = out
	p.lastProcCPU = cpuByPid
	p.lastProcTime = now
	sort.Slice(out, func(i, j int) bool {
		if out[i].CPUUtilPct != out[j].CPUUtilPct {
			return out[i].CPUUtilPct > out[j].CPUUtilPct
		}
		return out[i].MemRSSBytes > out[j].MemRSSBytes
	})
	if len(out) > 300 {
		out = out[:300]
	}
	return out, nil
}

// ProcessSamples 每进程归因样本（M2 / 2.2 / §6.11）。
// 依赖 Processes() 的最近一次结果（main 的 tick 同拍调用）；无数据返回 nil，不补 0。
func (p *LinuxProvider) ProcessSamples(ctx context.Context) ([]model.Sample, error) {
	p.mu.Lock()
	procs := p.lastProcs
	cpu := p.lastProcCPU
	pkgW, pkgWAt := p.pkgW, p.pkgWAt
	p.mu.Unlock()
	if len(procs) == 0 {
		return nil, nil
	}
	ts := time.Now().UnixMilli()
	plat, node := "linux", p.cfg.NodeID
	sumCPU := 0.0
	for _, pr := range procs {
		sumCPU += cpu[pr.PID]
	}
	attr := func(pid int, nm string) *model.Attribution {
		return &model.Attribution{ProcessID: pid, ProcessName: nm}
	}
	out := make([]model.Sample, 0, len(procs)*4)
	for _, pr := range procs {
		if v, ok := cpu[pr.PID]; ok {
			sm := model.F("process.cpu.util", v, "%", "proc", ts, plat, node)
			sm.Attribution = attr(pr.PID, pr.Name)
			out = append(out, sm)
		}
		if pr.MemRSSBytes > 0 {
			sm := model.F("process.mem.rss", float64(pr.MemRSSBytes), "bytes", "proc", ts, plat, node)
			sm.Attribution = attr(pr.PID, pr.Name)
			out = append(out, sm)
		}
		if pr.MemPSSBytes > 0 {
			sm := model.F("process.mem.pss", float64(pr.MemPSSBytes), "bytes", "proc", ts, plat, node)
			sm.Attribution = attr(pr.PID, pr.Name)
			out = append(out, sm)
		}
		// 每进程能耗归因（E.5）：整机功耗 × CPU 份额；无 RAPL 时退化为「占用 × 单核假设功耗」
		w := 0.0
		if pkgW > 0 && ts-pkgWAt < 10000 && sumCPU > 0 {
			w = pkgW * cpu[pr.PID] / sumCPU
		} else {
			w = cpu[pr.PID] / 100 * 7 // 无 RAPL：单核 ~7W 假设，estimate=true 如实标注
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

func (p *LinuxProvider) Capabilities() []model.CapabilityEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.caps == nil {
		return p.buildCaps()
	}
	return p.caps
}
