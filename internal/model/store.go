package model

import (
	"sort"
	"strconv"
	"strings"
	"sync"
)

const ringCapacity = 3600 // 每指标保留 ~1h @1s；M2 换 SQLite 降采样

// procRingCapacity 每（指标 × 进程）保留的归因历史点数（M2 堆叠归因，§6.11）。
const procRingCapacity = 1800

// Store 内存时序存储 + 最新快照 + seq 发号器（G.2）。
type Store struct {
	mu       sync.RWMutex
	seq      uint64
	latest   map[string]Sample
	rings    map[string][]Sample
	prings   map[string][]Sample // "metricKey|pid" -> 归因历史（2.2 堆叠面积图）
	procName map[int]string
	procs    []ProcessInfo
}

func NewStore() *Store {
	return &Store{latest: map[string]Sample{}, rings: map[string][]Sample{},
		prings: map[string][]Sample{}, procName: map[int]string{}}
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
		r := append(s.rings[sm.MetricKey], sm)
		if len(r) > ringCapacity {
			r = r[len(r)-ringCapacity:]
		}
		s.rings[sm.MetricKey] = r
		if sm.Attribution != nil && sm.Attribution.ProcessID > 0 {
			pk := procRingKey(sm.MetricKey, sm.Attribution.ProcessID)
			pr := append(s.prings[pk], sm)
			if len(pr) > procRingCapacity {
				pr = pr[len(pr)-procRingCapacity:]
			}
			s.prings[pk] = pr
		}
		out = append(out, sm)
	}
	return out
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
	ring := s.rings[key]
	var pts []Point
	var cur Point
	inited := false
	for _, sm := range ring {
		if sm.Value == nil {
			continue
		}
		if sm.TS < from || sm.TS > to {
			continue
		}
		bucket := sm.TS / stepMs * stepMs
		if !inited || bucket != cur.TS {
			if inited {
				pts = append(pts, cur)
			}
			cur = Point{TS: bucket, Avg: sm.Val(), N: 1}
			inited = true
		} else {
			cur.Avg = (cur.Avg*float64(cur.N) + sm.Val()) / float64(cur.N+1)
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
	for pk, ring := range s.prings {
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
		for _, sm := range ring {
			if sm.Value == nil || sm.TS < from || sm.TS > to {
				continue
			}
			a.estimate = a.estimate || sm.Estimate
			a.latest = sm.Val()
			b := sm.TS / stepMs * stepMs
			pt, ok := a.buckets[b]
			if !ok {
				pt = &Point{TS: b}
				a.buckets[b] = pt
			}
			pt.Avg = (pt.Avg*float64(pt.N) + sm.Val()) / float64(pt.N+1)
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
