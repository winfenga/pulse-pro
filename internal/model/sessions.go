package model

// Sessions：会话录制与回放（M6 / G.1 /api/v1/sessions / E.3 ReplayProvider 的数据源）。
//
// 布局：dataDir/sessions/<sid>.ndjson，sid = 本地时间 YYYYMMDD-HHMMSS。
//   首行 meta：{"meta":1,"sid":…,"node":…,"platform":…,"start":ms,"intervalMs":…}
//   样本行：与落盘库同口径（ts/key/value/unit/quality/estimate/pid），缺失 value=null 如实；
//   进程行：{"proc":1,"ts":…,"p":ProcessInfo}；告警行：{"alerts":1,"ts":…,"n":活动告警数}。
// 回放按「原始时间轴」映射：wall = startWall + (ts - start)，ReplayProvider 负责。
import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SessionInfo 会话列表项（GET /api/v1/sessions）。
type SessionInfo struct {
	SID        string `json:"sid"`
	Node       string `json:"node"`
	Platform   string `json:"platform"`
	Start      int64  `json:"start"`
	End        int64  `json:"end"`
	IntervalMs int64  `json:"intervalMs"`
	Samples    int    `json:"samples"`
	Procs      int    `json:"procs"`
	Bytes      int64  `json:"bytes"`
	Active     bool   `json:"active"` // 当前正在写的会话
}

// ProcSnap 进程快照 + 录制时刻（回放 Processes 按时间取最近一份）。
type ProcSnap struct {
	TS int64       `json:"ts"`
	P  ProcessInfo `json:"p"`
}

type Sessions struct {
	dir        string
	node       string
	platform   string
	intervalMs int64
	mu         sync.Mutex
	sid        string
	f          *os.File
	start      int64
	samples    int
	procs      int
	keepDays   int // 保留天数（≤0 = 不按天过期，§6.15③）
	maxKeep    int // 只保留最新 N 个归档会话（≤0 = 不限）
}

func NewSessions(dir, node, platform string, intervalMs int64, keepDays, maxKeep int) (*Sessions, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Sessions{dir: dir, node: node, platform: platform, intervalMs: intervalMs,
		keepDays: keepDays, maxKeep: maxKeep}
	s.rotateLocked(time.Now())
	return s, nil
}

// Retention 保留策略（GET /api/v1/sessions 如实回报）。
func (s *Sessions) Retention() (keepDays, maxKeep int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keepDays, s.maxKeep
}

// Prune 保留期清理（§6.15③）：按 sid 时间删过期归档会话；maxKeep>0 时只留最新 N 个。
// 当前录制中的会话恒保留。返回删除数。
func (s *Sessions) Prune(now time.Time) int {
	if s.keepDays <= 0 && s.maxKeep <= 0 {
		return 0
	}
	s.mu.Lock()
	cur := s.sid
	s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return 0
	}
	type item struct {
		sid string
		t   time.Time
	}
	items := []item{}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".ndjson") {
			continue
		}
		sid := strings.TrimSuffix(name, ".ndjson")
		if sid == cur {
			continue
		}
		t, err := time.ParseInLocation("20060102-150405", sid, time.Local)
		if err != nil {
			continue
		}
		items = append(items, item{sid, t})
	}
	rm := map[string]bool{}
	if s.keepDays > 0 {
		cut := now.AddDate(0, 0, -s.keepDays)
		for _, it := range items {
			if it.t.Before(cut) {
				rm[it.sid] = true
			}
		}
	}
	if s.maxKeep > 0 && len(items) > s.maxKeep {
		sort.Slice(items, func(i, j int) bool { return items[i].t.After(items[j].t) })
		for _, it := range items[s.maxKeep:] {
			rm[it.sid] = true
		}
	}
	n := 0
	for sid := range rm {
		if os.Remove(filepath.Join(s.dir, sid+".ndjson")) == nil {
			n++
		}
	}
	return n
}

func (s *Sessions) rotateLocked(now time.Time) {
	sid := now.Format("20060102-150405")
	if f, err := os.OpenFile(filepath.Join(s.dir, sid+".ndjson"),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		if s.f != nil {
			s.f.Close()
		}
		s.f, s.sid = f, sid
		s.start, s.samples, s.procs = now.UnixMilli(), 0, 0
		b, _ := json.Marshal(map[string]any{"meta": 1, "sid": sid, "node": s.node,
			"platform": s.platform, "start": s.start, "intervalMs": s.intervalMs})
		f.Write(append(b, '\n'))
	}
}

// New 新开一个会话（POST /api/v1/sessions）；返回 sid。
func (s *Sessions) New() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rotateLocked(time.Now())
	return s.sid
}

func (s *Sessions) Current() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sid
}

// Append 录一批样本 / 进程快照 / 活动告警数。
func (s *Sessions) Append(samples []Sample, procs []ProcessInfo, alerts *int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return
	}
	w := bufio.NewWriter(s.f)
	now := time.Now().UnixMilli()
	for _, sm := range samples {
		rec := struct {
			TS       int64    `json:"ts"`
			Key      string   `json:"key"`
			Value    *float64 `json:"value"`
			Unit     string   `json:"unit"`
			Quality  string   `json:"quality"`
			Estimate bool     `json:"estimate,omitempty"`
			PID      int      `json:"pid,omitempty"`
		}{sm.TS, sm.MetricKey, sm.Value, sm.Unit, sm.Quality, sm.Estimate, 0}
		if sm.Attribution != nil {
			rec.PID = sm.Attribution.ProcessID
		}
		if b, err := json.Marshal(rec); err == nil {
			w.Write(b)
			w.WriteByte('\n')
			s.samples++
		}
	}
	for _, p := range procs {
		if b, err := json.Marshal(map[string]any{"proc": 1, "ts": now, "p": p}); err == nil {
			w.Write(b)
			w.WriteByte('\n')
			s.procs++
		}
	}
	if alerts != nil {
		if b, err := json.Marshal(map[string]any{"alerts": 1, "ts": now, "n": *alerts}); err == nil {
			w.Write(b)
			w.WriteByte('\n')
		}
	}
	w.Flush()
}

// Delete 删一个会话文件（?id=）。
func (s *Sessions) Delete(sid string) bool {
	if sid == "" || strings.ContainsAny(sid, "/\\") {
		return false
	}
	s.mu.Lock()
	if sid == s.sid && s.f != nil {
		s.f.Close()
		s.f, s.sid = nil, ""
	}
	s.mu.Unlock()
	return os.Remove(filepath.Join(s.dir, sid+".ndjson")) == nil
}

// List 会话列表：meta 取首行；样本/进程计数与末行 ts 走字节级扫描。
// M9 提速：原逐行 json.Unmarshal 在长会话（35min×4 会话 ~40 万行）下 ~4.3s，
// 改 bytes.Count/LastIndex 后 ~50ms（reverify 的 -m 5 不再擦边 000）。
func (s *Sessions) List() []SessionInfo {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil
	}
	out := []SessionInfo{}
	cur := s.Current()
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".ndjson") {
			continue
		}
		sid := strings.TrimSuffix(name, ".ndjson")
		info := SessionInfo{SID: sid, Active: sid == cur}
		if fi, ferr := e.Info(); ferr == nil {
			info.Bytes = fi.Size()
		}
		b, rerr := os.ReadFile(filepath.Join(s.dir, name))
		if rerr != nil {
			out = append(out, info)
			continue
		}
		// meta：首行
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			var r struct {
				Meta     int    `json:"meta"`
				Node     string `json:"node"`
				Platform string `json:"platform"`
				Start    int64  `json:"start"`
				Interval int64  `json:"intervalMs"`
			}
			if json.Unmarshal(b[:i], &r) == nil && r.Meta == 1 {
				info.Node, info.Platform = r.Node, r.Platform
				info.Start, info.IntervalMs = r.Start, r.Interval
			}
		}
		info.Samples = bytes.Count(b, []byte(`"key":`))
		info.Procs = bytes.Count(b, []byte(`"proc":1`))
		// 末行 ts：文件尾部最后一次 "ts": 后的整数
		if i := bytes.LastIndex(b, []byte(`"ts":`)); i >= 0 {
			rest := b[i+4:]
			if j := bytes.IndexAny(rest, ",}"); j >= 0 {
				rest = rest[:j]
			}
			if v, perr := strconv.ParseInt(strings.TrimSpace(string(rest)), 10, 64); perr == nil {
				info.End = v
			}
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SID > out[j].SID })
	return out
}

// ReplayData 回放数据（GET /api/v1/sessions/replay?id=）：meta + 全样本 + 进程快照序列 + 告警数序列。
func (s *Sessions) ReplayData(sid string) (map[string]any, []Sample, []ProcSnap, []int, error) {
	return ReadSessionFile(filepath.Join(s.dir, sid+".ndjson"))
}

// ReadSessionFile 读单个会话文件（回放端点与 ReplayProvider 共用）。
func ReadSessionFile(path string) (map[string]any, []Sample, []ProcSnap, []int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	defer f.Close()
	meta := map[string]any{}
	samples := []Sample{}
	procs := []ProcSnap{}
	alerts := []int{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		var r struct {
			Meta  int         `json:"meta"`
			TS    int64       `json:"ts"`
			Key   string      `json:"key"`
			Value *float64    `json:"value"`
			Unit  string      `json:"unit"`
			Qual  string      `json:"quality"`
			Est   bool        `json:"estimate"`
			PID   int         `json:"pid"`
			Proc  int         `json:"proc"`
			P     ProcessInfo `json:"p"`
			Al    int         `json:"alerts"`
			N     int         `json:"n"`
			Sid   string      `json:"sid"`
			Node  string      `json:"node"`
			Plat  string      `json:"platform"`
			Start int64       `json:"start"`
			Ivl   int64       `json:"intervalMs"`
		}
		if json.Unmarshal(sc.Bytes(), &r) != nil {
			continue
		}
		if r.Meta == 1 {
			meta = map[string]any{"sid": r.Sid, "node": r.Node, "platform": r.Plat,
				"start": r.Start, "intervalMs": r.Ivl}
			continue
		}
		switch {
		case r.Proc == 1:
			procs = append(procs, ProcSnap{TS: r.TS, P: r.P})
		case r.Al == 1:
			alerts = append(alerts, r.N)
		default:
			samples = append(samples, Sample{TS: r.TS, MetricKey: r.Key, Value: r.Value,
				Unit: r.Unit, Quality: r.Qual, Estimate: r.Est})
			if r.PID > 0 {
				samples[len(samples)-1].Attribution = &Attribution{ProcessID: r.PID}
			}
		}
	}
	if sc.Err() != nil {
		return meta, samples, procs, alerts, sc.Err()
	}
	return meta, samples, procs, alerts, nil
}
