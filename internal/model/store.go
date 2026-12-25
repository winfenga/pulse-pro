package model

import (
	"sort"
	"strconv"
	"strings"
	"sync"
)

const ringCapacity = 3600 // 每指标保留 ~1h @1s；M2 换 SQLite 降采样

// procRingCapacity 每（指标 × 进程）保留的归因历史点数（M2 堆叠归因，§6.11）。
// M8 N2：1800→900（15min）——堆叠图主用短窗（5min/1h），环外区间由落盘库回落（/api/v1/history 的 source/warnings）。
const procRingCapacity = 900

// procRingPidCap 每归因键保留的进程数上限（M8 N2）。
// 旧实现无上限：每个新 pid 建环、死环永不清理（Windows 侧 WMI refresher 每 30s spawn 新 powershell、
// pid 滚动 churn，归因环 2.5h 膨胀到 ~1.7GB）。现在每键只留「最新值 Top N」——
// 堆叠图本来就取 Top N（ProcHistory limit），语义不损失。
const procRingPidCap = 192

// ringPt 紧凑环点：History/ProcHistory 只读 ts/val/est 三字段；完整 Sample（~144B + Attribution ~48B）
// 是其 ~8 倍开销。空值样本不入环（等价旧 History 跳过 Value==nil 的语义）。
type ringPt struct {
	ts  int64
	val float64
	est bool
}

// ring 定容环形缓冲（M8 N2：替代 append+reslice——旧法环满后 reslice 保留整个底层数组，
// 双倍浪费 + GC 抖动；环形缓冲 O(1) push、零浪费、内存可预算）。
type ring struct {
	pts    []ringPt
	head   int     // 下一写入位
	n      int     // 当前点数
	latest float64 // 最近值（每键 pid 上限淘汰的判据）
}

func newRing(capacity int) *ring {
	return &ring{pts: make([]ringPt, capacity)}
}

func (r *ring) push(p ringPt) {
	r.pts[r.head] = p
	r.head = (r.head + 1) % len(r.pts)
	if r.n < len(r.pts) {
		r.n++
	}
	r.latest = p.val
}

// all 按时间序（旧→新）返回副本。
func (r *ring) all() []ringPt {
	out := make([]ringPt, 0, r.n)
	if r.n < len(r.pts) {
		return append(out, r.pts[:r.head]...)
	}
	out = append(out, r.pts[r.head:]...)
	return append(out, r.pts[:r.head]...)
}

// Store 内存时序存储 + 最新快照 + seq 发号器（G.2）。
type Store struct {
	mu       sync.RWMutex
	seq      uint64
	latest   map[string]Sample
	rings    map[string]*ring
	prings   map[string]*ring // "metricKey|pid" -> 归因历史（2.2 堆叠面积图）
	procName map[int]string
	procs    []ProcessInfo
}

func NewStore() *Store {
	return &Store{latest: map[string]Sample{}, rings: map[string]*ring{},
		prings: map[string]*ring{}, procName: map[int]string{}}
}

// Push 发号、入环、更新最新值；返回带 seq 的副本。
// 带 Attribution.ProcessID 的样本额外进「按进程分环」，供堆叠归因回看历史（§6.11）。
func (s *Store) Push(in []Sample) []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Sample, 0, len(in))
	for _, sm := range in {
		s.seq++
		sm.Seq = s.seq
		s.latest[sm.MetricKey] = sm
		if sm.Value != nil {
			v := *sm.Value
			pt := ringPt{ts: sm.TS, val: v, est: sm.Estimate}
			r := s.rings[sm.MetricKey]
			if r == nil {
				r = newRing(ringCapacity)
				s.rings[sm.MetricKey] = r
			}
			r.push(pt)
			if sm.Attribution != nil && sm.Attribution.ProcessID > 0 {
				pk := procRingKey(sm.MetricKey, sm.Attribution.ProcessID)
				pr := s.prings[pk]
				if pr == nil {
					s.evictProcRingLocked(sm.MetricKey) // 每键 pid 上限（M8 N2）
					pr = newRing(procRingCapacity)
					s.prings[pk] = pr
				}
				pr.push(pt)
			}
		}
		out = append(out, sm)
	}
	return out
}

// evictProcRingLocked 每键 pid 上限：该键环数 ≥ procRingPidCap 时淘汰最新值最小者
// （堆叠图取 Top N，被淘汰的本就是不可见系列）。
func (s *Store) evictProcRingLocked(key string) {
	prefix := key + "|"
	n := 0
	worst, worstVal := "", 0.0
	for pk, r := range s.prings {
		if !strings.HasPrefix(pk, prefix) {
			continue
		}
		n++
		if n == 1 || r.latest < worstVal {
			worst, worstVal = pk, r.latest
		}
	}
	if n >= procRingPidCap {
		delete(s.prings, worst)
	}
}

// procRingKey 归因环键：metricKey|pid。
func procRingKey(metricKey string, pid int) string {
	return metricKey + "|" + strconv.Itoa(pid)
}

func (s *Store) Seq() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.seq
}

// Latest 返回最新快照；keys 非空时过滤。
func (s *Store) Latest(keys []string) []Sample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(keys) == 0 {
		out := make([]Sample, 0, len(s.latest))
		for _, v := range s.latest {
			out = append(out, v)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].MetricKey < out[j].MetricKey })
		return out
	}
	out := make([]Sample, 0, len(keys))
	for _, k := range keys {
		if v, ok := s.latest[k]; ok {
			out = append(out, v)
		}
	}
	return out
}

// Point 历史降采样点。
type Point struct {
	TS  int64   `json:"ts"`
	Avg float64 `json:"avg"`
	N   int     `json:"n"`
}

// History 按 step 分桶求均值（G.1 /api/v1/history 的自动降采样）。
func (s *Store) History(key string, from, to int64, stepMs int64) []Point {
	if stepMs <= 0 {
		stepMs = 1000
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	r := s.rings[key]
	if r == nil {
		return nil
	}
	var pts []Point
	var cur Point
	inited := false
	for _, p := range r.all() {
		if p.ts < from || p.ts > to {
			continue
		}
		bucket := p.ts / stepMs * stepMs
		if !inited || bucket != cur.TS {
			if inited {
				pts = append(pts, cur)
			}
			cur = Point{TS: bucket, Avg: p.val, N: 1}
			inited = true
		} else {
			cur.Avg = (cur.Avg*float64(cur.N) + p.val) / float64(cur.N+1)
			cur.N++
		}
	}
	if inited {
		pts = append(pts, cur)
	}
	return pts
}

func (s *Store) SetProcesses(p []ProcessInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.procs = p
	for _, pr := range p {
		s.procName[pr.PID] = pr.Name
	}
}

func (s *Store) Processes() []ProcessInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ProcessInfo, len(s.procs))
	copy(out, s.procs)
	sort.Slice(out, func(i, j int) bool { return out[i].CPUUtilPct > out[j].CPUUtilPct })
	return out
}

// ProcSeries 一个进程一条归因序列（2.2 堆叠面积图的单条系列）。
type ProcSeries struct {
	PID       int     `json:"pid"`
	Name      string  `json:"name"`
	MetricKey string  `json:"metricKey"`
	Samples   []Point `json:"points"`
	Latest    float64 `json:"latest"`
	Estimate  bool    `json:"estimate"`
}

// ProcKeys 返回归因环里已有的 metricKey 集合（供前端发现可堆叠的键）。
func (s *Store) ProcKeys() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := map[string]bool{}
	out := []string{}
	for k := range s.prings {
		mk := k
		if i := strings.Index(k, "|"); i >= 0 {
			mk = k[:i]
		}
		if !seen[mk] {
			seen[mk] = true
			out = append(out, mk)
		}
	}
	sort.Strings(out)
	return out
}

// ProcHistory 按进程拆分的历史序列（M2 / §6.11：真实历史堆叠，不用快照分带冒充）。
// key 为归因指标键（如 process.cpu.util / power.process.estimate）；limit 限制系列条数（按最新值降序取 Top）。
func (s *Store) ProcHistory(key string, from, to int64, stepMs int64, limit int) []ProcSeries {
	if stepMs <= 0 {
		stepMs = 1000
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	type acc struct {
		pid      int
		latest   float64
		estimate bool
		buckets  map[int64]*Point
	}
	byPid := map[int]*acc{}
	prefix := key + "|"
	for pk, r := range s.prings {
		if !strings.HasPrefix(pk, prefix) {
			continue
		}
		pid, err := strconv.Atoi(pk[len(prefix):])
		if err != nil {
			continue
		}
		a := byPid[pid]
		if a == nil {
			a = &acc{pid: pid, buckets: map[int64]*Point{}}
			byPid[pid] = a
		}
		for _, p := range r.all() {
			if p.ts < from || p.ts > to {
				continue
			}
			a.estimate = a.estimate || p.est
			a.latest = p.val
			b := p.ts / stepMs * stepMs
			pt, ok := a.buckets[b]
			if !ok {
				pt = &Point{TS: b}
				a.buckets[b] = pt
			}
			pt.Avg = (pt.Avg*float64(pt.N) + p.val) / float64(pt.N+1)
			pt.N++
		}
	}
	out := make([]ProcSeries, 0, len(byPid))
	for pid, a := range byPid {
		pts := make([]Point, 0, len(a.buckets))
		for _, p := range a.buckets {
			pts = append(pts, *p)
		}
		sort.Slice(pts, func(i, j int) bool { return pts[i].TS < pts[j].TS })
		out = append(out, ProcSeries{PID: pid, Name: s.procName[pid], MetricKey: key,
			Samples: pts, Latest: a.latest, Estimate: a.estimate})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Latest > out[j].Latest })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// StoreStats 环占用统计（-debug 周期日志；M8 N2 开销专项的证据面）。
type StoreStats struct {
	Rings      int `json:"rings"`      // 主环数（指标键）
	ProcRings  int `json:"procRings"`  // 归因环数（键 × pid，≤ 键数 × procRingPidCap）
	RingPoints int `json:"ringPoints"` // 主环总点数
	ProcPoints int `json:"procPoints"` // 归因环总点数
}

func (s *Store) Stats() StoreStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := StoreStats{Rings: len(s.rings), ProcRings: len(s.prings)}
	for _, r := range s.rings {
		st.RingPoints += r.n
	}
	for _, r := range s.prings {
		st.ProcPoints += r.n
	}
	return st
}
