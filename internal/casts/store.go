// Package casts：Pulse Cast 服务端（SRS K.6 数据模型 / K.5 解析 / K.9 验收 C-D）。
// 内存环（最近 N 帧，WS 断连重连按 seq 增量补帧）+ NDJSON 落盘（回放与留存期清理）。
// 解析：tqdm/块符号/Step/下载吞吐 → verified；纯日志 → heartbeat（不冒充百分比）；
// 完全静默 → inferred（必须标注）；连续同型进度行去重（展示留最新、回放留全部）。
package casts

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"pulsepro/internal/cast"
)

const frameRingCap = 4096 // 服务端帧环（补帧窗口）

// GapRange 补不上的 seq 区间（K.4：明确标注「已丢弃」，不静默造假）。
type GapRange struct {
	From uint64 `json:"from"`
	To   uint64 `json:"to"`
}

// Record 一个 cast 会话。
type Record struct {
	mu sync.Mutex
	ID string

	cast.CastMeta
	State      string // running | ended
	LastSeq    uint64
	FirstSeq   uint64 // 帧环内最老 seq（补帧下界）
	DroppedB   int64
	DroppedL   int64
	Progress   cast.CastProgress
	LastPKey   string
	Gaps       []GapRange
	LastByteTS int64
	Stalled    bool
	StalledAt  int64 // 本次 stalled 起点（告警去重）
	Hinted     bool
	HeartN     int64
	HeartT0    int64
	Frames     []cast.Frame // 环形（len = frameRingCap 上限）
	FHead      int
	FCount     int

	file   *os.File
	closed bool
}

// Store cast 存储 + 广播。
type Store struct {
	mu        sync.Mutex
	dir       string
	keepDays  int
	stalledS  int
	broadcast func(any)
	procInfo  func(pid int) (cpuPct float64, rssBytes int64, ok bool)
	records   map[string]*Record
	order     []string
}

// New 建存储。dir=<dataDir>/casts；broadcast=hub.Broadcast；stalledS 默认 120（K.5）。
func New(dir string, keepDays, stalledS int, broadcast func(any)) *Store {
	os.MkdirAll(dir, 0o755)
	s := &Store{dir: dir, keepDays: keepDays, stalledS: stalledS,
		broadcast: broadcast, records: map[string]*Record{}}
	if stalledS <= 0 {
		s.stalledS = 120
	}
	return s
}

// SetProcInfo 进程活动查询（inferred 标注：无字节但有 PID 与 CPU/IO 活动，K.5）。
func (s *Store) SetProcInfo(f func(pid int) (cpuPct float64, rssBytes int64, ok bool)) {
	s.procInfo = f
}

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".ndjson") }

func appendLine(f *os.File, v any) {
	if f == nil {
		return
	}
	b, _ := json.Marshal(v)
	f.Write(append(b, '\n'))
}

// Hello 注册 cast（POST /api/v1/casts）。
func (s *Store) Hello(m cast.CastMeta) *Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.records[m.CastID]; ok {
		return r
	}
	f, _ := os.OpenFile(s.path(m.CastID), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	r := &Record{ID: m.CastID, CastMeta: m, State: "running",
		LastByteTS: m.StartedAt, HeartT0: m.StartedAt,
		Frames: make([]cast.Frame, frameRingCap), file: f}
	if m.Tag == "" {
		r.Tag = "untagged"
	}
	appendLine(f, map[string]any{"t": "meta", "meta": m})
	s.records[m.CastID] = r
	s.order = append(s.order, m.CastID)
	s.broadcast(map[string]any{"type": "cast_hello", "ts": time.Now().UnixMilli(), "cast": r.view()})
	return r
}

// Chunks 批量帧入库（POST /casts/:id/chunks）。返回服务端已确认最高 seq 与补帧缺口。
func (s *Store) Chunks(id string, frames []cast.Frame) (lastSeq, gapFrom, gapTo uint64) {
	s.mu.Lock()
	r := s.records[id]
	if r == nil {
		s.mu.Unlock()
		// 未 Hello 先到（服务端重启/丢包）：建占位记录续接
		s.mu.Lock()
		if r2, ok := s.records[id]; ok {
			r = r2
		} else {
			f, _ := os.OpenFile(s.path(id), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			r = &Record{ID: id, CastMeta: cast.CastMeta{CastID: id, Tag: "recovered",
				Platform: "unknown", StartedAt: time.Now().UnixMilli()},
				State: "running", LastByteTS: time.Now().UnixMilli(),
				Frames: make([]cast.Frame, frameRingCap), file: f}
			s.records[id] = r
			s.order = append(s.order, id)
		}
	}
	r.mu.Lock()
	if len(frames) > 0 {
		minSeq := frames[0].Seq
		if minSeq > r.LastSeq+1 && r.LastSeq > 0 {
			gapFrom, gapTo = r.LastSeq+1, minSeq-1
			r.Gaps = append(r.Gaps, GapRange{From: gapFrom, To: gapTo})
			appendLine(r.file, map[string]any{"t": "gap", "from": gapFrom, "to": gapTo})
		}
		for _, fr := range frames {
			if fr.Seq <= r.LastSeq {
				continue // 幂等：seq 去重（断连重连增量补帧）
			}
			if r.FirstSeq == 0 {
				r.FirstSeq = fr.Seq
			}
			r.LastSeq = fr.Seq
			r.LastByteTS = fr.TS
			// 帧环追加
			idx := (r.FHead + r.FCount) % frameRingCap
			if r.FCount == frameRingCap {
				r.FHead = (r.FHead + 1) % frameRingCap
				r.FCount--
				idx = (r.FHead + r.FCount) % frameRingCap
			}
			r.Frames[idx] = fr
			r.FCount++
			r.Stalled = false // 有新字节 → stalled 解除
			appendLine(r.file, map[string]any{"t": "frame", "seq": fr.Seq, "ch": string(fr.Ch),
				"text": fr.Text, "ts": fr.TS})
			// 解析（K.5）
			s.parseFrameLocked(r, fr)
			// 广播 cast_chunk（同连接/同鉴权；批量帧优先于投影渲染由前端节流承担）
			s.broadcastSafe(map[string]any{"type": "cast_chunk", "ts": fr.TS,
				"castId": id, "seq": fr.Seq, "ch": string(fr.Ch), "text": fr.Text})
		}
		lastSeq = r.LastSeq
	}
	r.mu.Unlock()
	s.mu.Unlock()
	return lastSeq, gapFrom, gapTo
}

func (s *Store) broadcastSafe(obj any) {
	if s.broadcast != nil {
		s.broadcast(obj)
	}
}

// parseFrameLocked 解析 + 去重 + heartbeat/stalled/bufferHint（调用方持 r.mu）。
func (s *Store) parseFrameLocked(r *Record, fr cast.Frame) {
	p, matched := cast.ParseFrame(fr.Text)
	p.TS = fr.TS
	if !r.Hinted {
		if h := cast.BufferHint(r.Cmd); h != "" {
			r.Hinted = true
			p.BufferHint = h
			s.broadcastSafe(map[string]any{"type": "cast_progress", "ts": fr.TS,
				"castId": r.ID, "progress": p, "note": h})
		}
	}
	if matched {
		key := p.DedupKey()
		if key == r.LastPKey {
			return // 连续同型进度行：展示留最新（帧环已留全部，回放不丢）
		}
		r.LastPKey = key
		r.Progress = p
		r.Stalled = false
		s.broadcastSafe(map[string]any{"type": "cast_progress", "ts": fr.TS,
			"castId": r.ID, "progress": p})
		return
	}
	// 纯日志 → heartbeat（不冒充百分比）
	r.HeartN++
	if r.HeartT0 == 0 {
		r.HeartT0 = fr.TS
	}
	if fr.TS-r.HeartT0 >= 2000 || r.HeartN%64 == 0 {
		rate := float64(r.HeartN) * 1000 / float64(max64(1, fr.TS-r.HeartT0))
		hb := cast.CastProgress{Kind: "heartbeat", Quality: "heartbeat",
			HeartLines: r.HeartN, HeartRate: rate, LastLine: truncate(fr.Text, 100), TS: fr.TS}
		r.Progress = hb
		s.broadcastSafe(map[string]any{"type": "cast_progress", "ts": fr.TS,
			"castId": r.ID, "progress": hb})
		r.HeartT0 = fr.TS
		r.HeartN = 0
	}
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// End cast 结束（POST /casts/:id/end）：退出码 + 丢弃计数（K.3 可观测）。
func (s *Store) End(id string, exitCode int, endedAt int64, db, dl int64) {
	s.mu.Lock()
	r := s.records[id]
	s.mu.Unlock()
	if r == nil {
		return
	}
	r.mu.Lock()
	r.State = "ended"
	r.EndedAt = endedAt
	ec := exitCode
	r.ExitCode = &ec
	r.DroppedB, r.DroppedL = db, dl
	appendLine(r.file, map[string]any{"t": "end", "exitCode": exitCode, "endedAt": endedAt,
		"droppedBytes": db, "droppedLines": dl})
	view := r.view()
	r.mu.Unlock()
	s.broadcastSafe(map[string]any{"type": "cast_end", "ts": time.Now().UnixMilli(), "cast": view})
}

// StalledTick 周期检查：超阈值无新字节且进程仍在 → 提示级告警（不杀进程，K.5）。
func (s *Store) StalledTick() {
	s.mu.Lock()
	ids := append([]string(nil), s.order...)
	s.mu.Unlock()
	now := time.Now().UnixMilli()
	for _, id := range ids {
		s.mu.Lock()
		r := s.records[id]
		s.mu.Unlock()
		if r == nil {
			continue
		}
		r.mu.Lock()
		if r.State != "running" || r.Stalled {
			r.mu.Unlock()
			continue
		}
		idle := now - r.LastByteTS
		if idle > int64(s.stalledS)*1000 {
			r.Stalled = true
			r.StalledAt = now
			r.Progress.Stalled = true
			msg := fmt.Sprintf("cast %s（%s）已 %ds 无新输出；进程仍在（pid %d），不杀（K.5 stalled 提示级）",
				r.ID, r.Tag, idle/1000, r.PID)
			// 完全静默 → inferred 标注 + 进程活动（K.5）
			note := "运行中·无输出"
			if s.procInfo != nil {
				if cpu, rss, ok := s.procInfo(r.PID); ok {
					note = fmt.Sprintf("运行中·无输出（进程活动 CPU %.1f%% / RSS %.1f MB）",
						cpu, float64(rss)/1048576)
				}
			}
			r.Progress.Kind = "inferred"
			r.Progress.Quality = "inferred"
			r.Progress.Note = note
			appendLine(r.file, map[string]any{"t": "stalled", "idleMs": idle, "note": note})
			r.mu.Unlock()
			s.broadcastSafe(map[string]any{"type": "alert", "ts": now, "alerts": []map[string]any{{
				"id": r.ID, "metricKey": "cast.stalled", "level": "info",
				"state": "active", "message": msg, "durationS": int(idle / 1000),
				"startedAt": r.StalledAt, "updatedAt": now, "nodeId": r.NodeID,
			}}})
			s.broadcastSafe(map[string]any{"type": "cast_progress", "ts": now,
				"castId": r.ID, "progress": r.Progress})
			continue
		}
		r.mu.Unlock()
	}
}

// ── 查询（REST /api/v1/casts*） ────────────────────────────────────

func (r *Record) view() map[string]any {
	return map[string]any{
		"castId": r.ID, "tag": r.Tag, "cmd": r.Cmd, "pid": r.PID,
		"platform": r.Platform, "nodeId": r.NodeID, "startedAt": r.StartedAt,
		"endedAt": r.EndedAt, "exitCode": r.ExitCode, "state": r.State,
		"lastSeq": r.LastSeq, "firstSeq": r.FirstSeq,
		"droppedBytes": r.DroppedB, "droppedLines": r.DroppedL,
		"progress": r.Progress, "quality": r.Progress.Quality, "mode": r.Mode,
		"queueMb": r.QueueMB, "queueLines": r.QueueLn, "drop": r.Drop,
	}
}

// KeepDays 留存期（REST retention 回报用）。
func (s *Store) KeepDays() int { return s.keepDays }

// List 列表：内存活跃 + 磁盘历史（meta 行字节扫，sessions.List 同口径）。
func (s *Store) List() []map[string]any {
	s.mu.Lock()
	seen := map[string]bool{}
	out := []map[string]any{}
	for _, id := range s.order {
		if r := s.records[id]; r != nil {
			r.mu.Lock()
			out = append(out, r.view())
			r.mu.Unlock()
			seen[id] = true
		}
	}
	s.mu.Unlock()
	// 磁盘历史（未入内存的）
	if ents, err := os.ReadDir(s.dir); err == nil {
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".ndjson") || seen[strings.TrimSuffix(e.Name(), ".ndjson")] {
				continue
			}
			if m := s.readFileMeta(filepath.Join(s.dir, e.Name())); m != nil {
				out = append(out, m)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return asInt(out[i]["startedAt"]) < asInt(out[j]["startedAt"])
	})
	return out
}

func asInt(v any) int64 {
	if f, ok := v.(float64); ok {
		return int64(f)
	}
	return 0
}

func (s *Store) readFileMeta(path string) map[string]any {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 4<<20)
	var meta map[string]any
	state := "running"
	var exitCode any
	var endedAt any
	var db, dl int64
	var lastSeq uint64
	var firstSeq uint64
	var prog cast.CastProgress
	for sc.Scan() {
		var line struct {
			T            string             `json:"t"`
			Meta         *cast.CastMeta     `json:"meta"`
			Seq          uint64             `json:"seq"`
			Progress     *cast.CastProgress `json:"progress"`
			ExitCode     *int               `json:"exitCode"`
			EndedAt      *int64             `json:"endedAt"`
			DroppedBytes *int64             `json:"droppedBytes"`
			DroppedLines *int64             `json:"droppedLines"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		switch line.T {
		case "meta":
			if line.Meta != nil {
				meta = map[string]any{
					"castId": line.Meta.CastID, "tag": line.Meta.Tag, "cmd": line.Meta.Cmd,
					"pid": line.Meta.PID, "platform": line.Meta.Platform, "nodeId": line.Meta.NodeID,
					"startedAt": line.Meta.StartedAt, "mode": line.Meta.Mode,
				}
			}
		case "frame":
			if line.Seq > lastSeq {
				lastSeq = line.Seq
			}
			if firstSeq == 0 {
				firstSeq = line.Seq
			}
		case "progress":
			if line.Progress != nil {
				prog = *line.Progress
			}
		case "end":
			state = "ended"
			exitCode = line.ExitCode
			endedAt = line.EndedAt
			if line.DroppedBytes != nil {
				db = *line.DroppedBytes
			}
			if line.DroppedLines != nil {
				dl = *line.DroppedLines
			}
		}
	}
	if meta == nil {
		return nil
	}
	meta["state"] = state
	meta["lastSeq"] = lastSeq
	meta["firstSeq"] = firstSeq
	meta["exitCode"] = exitCode
	meta["endedAt"] = endedAt
	meta["droppedBytes"] = db
	meta["droppedLines"] = dl
	meta["quality"] = prog.Quality
	return meta
}

// Get 单 cast 摘要；Replay 回放（meta + 全部帧 + 进度 + 缺口）。
func (s *Store) Get(id string) map[string]any {
	s.mu.Lock()
	r := s.records[id]
	s.mu.Unlock()
	if r != nil {
		r.mu.Lock()
		v := r.view()
		r.mu.Unlock()
		return v
	}
	return s.readFileMeta(s.path(id))
}

func (s *Store) Replay(id string) (map[string]any, []cast.Frame, []GapRange, bool) {
	s.mu.Lock()
	r := s.records[id]
	s.mu.Unlock()
	if r != nil {
		r.mu.Lock()
		meta := r.view()
		frames := make([]cast.Frame, 0, r.FCount)
		for i := 0; i < r.FCount; i++ {
			frames = append(frames, r.Frames[(r.FHead+i)%frameRingCap])
		}
		gaps := append([]GapRange(nil), r.Gaps...)
		prog := r.Progress
		r.mu.Unlock()
		meta["progress"] = prog
		return meta, frames, gaps, true
	}
	// 磁盘回放（全文）
	path := s.path(id)
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, nil, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	var meta map[string]any
	frames := []cast.Frame{}
	gaps := []GapRange{}
	prog := cast.CastProgress{}
	var endExit *int
	var endAt int64
	var firstSeq uint64
	for sc.Scan() {
		var line struct {
			T        string             `json:"t"`
			Meta     *cast.CastMeta     `json:"meta"`
			Seq      uint64             `json:"seq"`
			Ch       string             `json:"ch"`
			Text     string             `json:"text"`
			TS       int64              `json:"ts"`
			Progress *cast.CastProgress `json:"progress"`
			From     uint64             `json:"from"`
			To       uint64             `json:"to"`
			ExitCode *int               `json:"exitCode"`
			EndedAt  *int64             `json:"endedAt"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		switch line.T {
		case "meta":
			if line.Meta != nil {
				meta = lineMeta(line.Meta)
			}
		case "frame":
			ch := byte('o')
			if line.Ch == "e" {
				ch = 'e'
			}
			frames = append(frames, cast.Frame{Seq: line.Seq, Ch: ch, Text: line.Text, TS: line.TS})
			if firstSeq == 0 {
				firstSeq = line.Seq
			}
		case "progress":
			if line.Progress != nil {
				prog = *line.Progress
			}
		case "gap":
			gaps = append(gaps, GapRange{From: line.From, To: line.To})
		case "end":
			endExit = line.ExitCode
			if line.EndedAt != nil {
				endAt = *line.EndedAt
			}
		}
	}
	if meta == nil {
		return nil, nil, nil, false
	}
	if endAt > 0 {
		meta["state"] = "ended"
		meta["endedAt"] = endAt
		meta["exitCode"] = endExit
	}
	meta["firstSeq"] = firstSeq
	meta["progress"] = prog
	return meta, frames, gaps, true
}

func lineMeta(m *cast.CastMeta) map[string]any {
	return map[string]any{
		"castId": m.CastID, "tag": m.Tag, "cmd": m.Cmd, "pid": m.PID,
		"platform": m.Platform, "nodeId": m.NodeID, "startedAt": m.StartedAt,
		"endedAt": m.EndedAt, "exitCode": m.ExitCode, "mode": m.Mode,
		"state": stateOf(m),
	}
}

func stateOf(m *cast.CastMeta) string {
	if m.EndedAt > 0 {
		return "ended"
	}
	return "running"
}

// Snapshot 紧凑快照（GET /casts/:id/snapshot；L.3 casts 层口径）。
func (s *Store) Snapshot(id string) map[string]any {
	v := s.Get(id)
	if v == nil {
		return nil
	}
	v["snapshot"] = true
	return v
}

// Delete 删除（内存 + 文件）。
func (s *Store) Delete(id string) bool {
	s.mu.Lock()
	r := s.records[id]
	delete(s.records, id)
	for i, x := range s.order {
		if x == id {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
	s.mu.Unlock()
	if r != nil {
		r.mu.Lock()
		if r.file != nil {
			r.file.Close()
			r.closed = true
		}
		r.mu.Unlock()
	}
	return os.Remove(s.path(id)) == nil
}

// Prune 留存期自动清理（K.6：可配保留期；默认 7 天，≤0 不按天）。
func (s *Store) Prune(now time.Time) int {
	if s.keepDays <= 0 {
		return 0
	}
	cut := now.Add(-time.Duration(s.keepDays) * 24 * time.Hour).UnixMilli()
	n := 0
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return 0
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ndjson") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".ndjson")
		var started int64
		if m := s.readFileMeta(filepath.Join(s.dir, e.Name())); m != nil {
			started = asInt(m["startedAt"])
		}
		if started > 0 && started < cut {
			s.Delete(id)
			n++
		}
	}
	return n
}
