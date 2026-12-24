package provider

// ReplayProvider：E.3 五种实现之 replay（M6 / 会话录制回放）。
//
// 读会话 NDJSON（model.ReadSessionFile），按**原始时间轴**回放：
// wall = startWall + (ts - meta.start)；Collect/ProcessSamples 返回模拟时钟区间内的样本
// （seq 递增、TS 重映射到墙钟），Processes 取 ≤ 模拟时钟的最近进程快照。
// 能力清单由录制键如实生成：录到非空值 = supported，全 null = unsupported（不补 0）。
import (
	"context"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"pulsepro/internal/model"
)

type ReplayProvider struct {
	path      string
	cfg       Config
	mu        sync.Mutex
	meta      map[string]any
	start     int64
	samples   []model.Sample
	procs     []model.ProcSnap
	seq       uint64
	startWall int64
	lastSim   int64 // 已回放到的会话 ts（不含）
}

func NewReplayProvider(cfg Config, path string) *ReplayProvider {
	return &ReplayProvider{path: path, cfg: cfg}
}

func (p *ReplayProvider) Name() string { return "replay" }
func (p *ReplayProvider) Platform() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s, ok := p.meta["platform"].(string); ok && s != "" {
		return s
	}
	return "replay"
}

func (p *ReplayProvider) Start(ctx context.Context) error {
	meta, samples, procs, _, err := model.ReadSessionFile(p.path)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.meta, p.samples, p.procs = meta, samples, procs
	p.startWall = time.Now().UnixMilli()
	if s, ok := meta["start"].(int64); ok {
		p.start = s
	} else {
		p.start = p.startWall
	}
	p.lastSim = p.start - 1
	p.mu.Unlock()
	return nil
}

func (p *ReplayProvider) Stop() error { return nil }

func (p *ReplayProvider) simNow() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.start + (time.Now().UnixMilli() - p.startWall)
}

// Collect 系统级样本（录制时 PID==0 的那些），TS 重映射到墙钟、seq 递增。
func (p *ReplayProvider) Collect(ctx context.Context) ([]model.Sample, error) {
	now := p.simNow()
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []model.Sample
	for _, s := range p.samples {
		if s.Attribution != nil || s.TS <= p.lastSim || s.TS > now {
			continue
		}
		wall := p.startWall + (s.TS - p.start)
		p.seq++
		s.TS, s.Seq = wall, p.seq
		out = append(out, s)
	}
	if len(out) > 0 {
		p.lastSim = now
	} else if now > p.lastSim {
		p.lastSim = now
	}
	return out, nil
}

// ProcessSamples 每进程归因样本（录制时带 pid 的那些）。
func (p *ReplayProvider) ProcessSamples(ctx context.Context) ([]model.Sample, error) {
	now := p.simNow()
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []model.Sample
	for _, s := range p.samples {
		if s.Attribution == nil || s.TS <= p.lastSim || s.TS > now {
			continue
		}
		wall := p.startWall + (s.TS - p.start)
		p.seq++
		s.TS, s.Seq = wall, p.seq
		out = append(out, s)
	}
	return out, nil
}

// Processes 当前回放拍的进程快照（§6.15⑤）：优先取录制在 (lastSim, now] 拍窗内的
// 快照（每 pid 最新）；拍窗内没录到（如录制只覆盖部分拍）时回落到 ≤ lastSim 的
// 最近快照，如实不造假。
func (p *ReplayProvider) Processes(ctx context.Context) ([]model.ProcessInfo, error) {
	now := p.simNow()
	p.mu.Lock()
	defer p.mu.Unlock()
	latest := map[int]model.ProcessInfo{}
	for _, pr := range p.procs {
		if pr.TS == 0 || pr.TS <= now {
			latest[pr.P.PID] = pr.P
		}
	}
	out := make([]model.ProcessInfo, 0, len(latest))
	for _, v := range latest {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CPUUtilPct > out[j].CPUUtilPct })
	return out, nil
}

// Capabilities 由录制键如实生成（G.3：缺失不补 0）。
func (p *ReplayProvider) Capabilities() []model.CapabilityEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	type agg struct {
		seen, valued int
		unit         string
		est          bool
	}
	m := map[string]*agg{}
	order := []string{}
	for _, s := range p.samples {
		a, ok := m[s.MetricKey]
		if !ok {
			a = &agg{unit: s.Unit, est: s.Estimate}
			m[s.MetricKey] = a
			order = append(order, s.MetricKey)
		}
		a.seen++
		if s.Value != nil {
			a.valued++
		}
	}
	sort.Strings(order)
	out := make([]model.CapabilityEntry, 0, len(order))
	ivl := 1000
	if v, ok := p.meta["intervalMs"].(int64); ok && v > 0 {
		ivl = int(v)
	}
	for _, k := range order {
		a := m[k]
		sup, note := model.Unsupported, "会话未录到非空值"
		if a.valued > 0 {
			sup, note = model.Supported, "会话录制回放（replay）"
		}
		e := model.CapabilityEntry{MetricKey: k, Support: sup, DefaultIntervalMs: ivl,
			Source: "replay", Note: note, ProcessAttributable: false}
		if len(k) > 8 && k[:8] == "process." {
			e.ProcessAttributable = true
		}
		out = append(out, e)
	}
	return out
}

// latestSession 在会话目录里挑最新一个 .ndjson（-provider replay 未给 -session 时用）。
func LatestSessionFile(dir string) string {
	entries, err := filepath.Glob(filepath.Join(dir, "*.ndjson"))
	if err != nil || len(entries) == 0 {
		return ""
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i] > entries[j] })
	return entries[0]
}
