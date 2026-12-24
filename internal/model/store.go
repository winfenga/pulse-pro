package model

import (
	"sort"
	"sync"
)

const ringCapacity = 3600 // 每指标保留 ~1h @1s；M2 换 SQLite 降采样

// Store 内存时序存储 + 最新快照 + seq 发号器（G.2）。
type Store struct {
	mu       sync.RWMutex
	seq      uint64
	latest   map[string]Sample
	rings    map[string][]Sample
	procs    []ProcessInfo
}

func NewStore() *Store {
	return &Store{latest: map[string]Sample{}, rings: map[string][]Sample{}}
}

// Push 发号、入环、更新最新值；返回带 seq 的副本。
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
		out = append(out, sm)
	}
	return out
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
}

func (s *Store) Processes() []ProcessInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ProcessInfo, len(s.procs))
	copy(out, s.procs)
	sort.Slice(out, func(i, j int) bool { return out[i].CPUUtilPct > out[j].CPUUtilPct })
	return out
}