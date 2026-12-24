package provider

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"runtime"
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
	lastTotalDelta uint64
	lastProcTime   int64
	lastCollect    time.Time
	ncpu           int
	caps           []model.CapabilityEntry
	hwmons         []hwmonInput // 启动时扫描好的传感器读数路径
	rapls          []string
	bats           []string
}

type hwmonInput struct {
	path  string
	key   string
	unit  string
	scale float64
	label string
}

func NewLinuxProvider(cfg Config) *LinuxProvider {
	return &LinuxProvider{cfg: cfg, prev: map[string][2]uint64{}, procPrev: map[int][3]uint64{}, ncpu: runtime.NumCPU()}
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
	p.caps = p.buildCaps()
	return nil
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
				add("cpu.core"+line[3:]+".util", model.Supported, 1000, false, false, "proc", "")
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
	add("net.<iface>.rx.bps", model.Supported, 1000, true, false, "proc", "/proc/net/dev")
	add("net.<iface>.tx.bps", model.Supported, 1000, true, false, "proc", "/proc/net/dev")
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
	} else {
		add("battery.capacity.percent_capacity", model.Unsupported, 5000, false, false, "power_supply", "无电池设备")
	}
	// GPU：骨架期不绑 NVML（M2）
	add("gpu.0.util", model.Unsupported, 1000, true, false, "nvml", "M2 接入 NVML/ROCm/libdrm")
	add("gpu.0.vram.bytes", model.Unsupported, 1000, true, false, "nvml", "M2 接入 NVML")
	add("gpu.0.temp_c", model.Unsupported, 1000, false, false, "nvml", "M2 接入 NVML")
	add("power.process.estimate", model.Unsupported, 1000, true, false, "estimated", "每进程能耗归因 M2，estimate=true")
	return caps
}

// cpuStat 解析 /proc/stat 首行与每核行 -> key -> {busy,total}
func cpuStat() map[string][2]uint64 {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return nil
	}
	defer f.Close()
	out := map[string][2]uint64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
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
	return out
}

func (p *LinuxProvider) Collect(ctx context.Context) ([]model.Sample, error) {
	now := time.Now()
	ts := now.UnixMilli()
	plat, node := "linux", p.cfg.NodeID
	var out []model.Sample
	p.mu.Lock()
	defer p.mu.Unlock()

	// --- CPU ---
	cur := cpuStat()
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

	// --- 磁盘（sector 差分 -> bps，墙钟计时）---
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
			pk := "dsec:" + name
			prev, has := p.prev[pk]
			p.prev[pk] = [2]uint64{rsec, wsec}
			if has {
				out = append(out,
					model.F("disk."+name+".read.bps", float64(rsec-prev[0])*512/elapsed, "bps", "proc", ts, plat, node),
					model.F("disk."+name+".write.bps", float64(wsec-prev[1])*512/elapsed, "bps", "proc", ts, plat, node))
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
		}
	}

	// --- 电池 ---
	for _, path := range p.bats {
		if v, ok := readFirstFloat(path); ok {
			out = append(out, model.F("battery.capacity.percent_capacity", v, "percent_capacity", "power_supply", ts, plat, node))
			break
		}
	}

	p.lastCollect = now
	return out, nil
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
	elapsed := float64(now-p.lastProcTime) / 1000
	if elapsed <= 0 {
		elapsed = 1
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []model.ProcessInfo
	newPrev := map[int][3]uint64{}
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
		ticks := utime + stime
		newPrev[pid] = [3]uint64{ticks, uint64(now), 0}
		old, has := p.procPrev[pid]
		var cpu float64
		if has && ticks >= old[0] && p.lastTotalDelta > 0 {
			cpu = float64(ticks-old[0]) / (elapsed * 100 * float64(p.ncpu)) * 100
		}
		cmd := ""
		if cb, err := os.ReadFile("/proc/" + e.Name() + "/cmdline"); err == nil {
			cmd = strings.ReplaceAll(string(cb), "\x00", " ")
			if len(cmd) > 120 {
				cmd = cmd[:120]
			}
		}
		out = append(out, model.ProcessInfo{PID: pid, Name: name, PPID: ppid,
			CPUUtilPct: cpu, MemRSSBytes: int64(rssPages) * 4096, Cmdline: cmd})
	}
	p.procPrev = newPrev
	p.lastProcTime = now
	if len(out) > 300 {
		out = out[:300]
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
