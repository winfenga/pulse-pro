package model

// TDB：本地落盘时序库（SRS 2.7 / 附录 C「嵌入式时序库，原始高频自动降采样」/ §6.5）。
//
// 零外部依赖（go.mod 保持标准库）：不引 SQLite 驱动，改用「NDJSON 分片 + 压实」自研最小时序库。
//   raw-<YYYYMMDD-HH>.jsonl  原始高频（采集间隔原样），按小时分片
//   agg-<YYYYMMDD>.jsonl     降采样桶（默认 5 分钟均值），按天分片
//
// 口径（与 G.2 一致）：缺失值 value=null 如实落盘不补 0；桶点带 n（样本数）；estimate 透传。
// 保留期：原始片 retentionDays 天（默认 7），聚合片 30 天（2.7「回看过去 7/30 天」）。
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
)

const (
	rawRetentionDays = 7
	aggRetentionDays = 30
	defaultAggStepMs = 5 * 60 * 1000
	rawShardPerHour  = true
	// rawKeepAfter：原始片压实前的保留窗口（10 分钟）。更早的分片压成 5 分钟聚合桶，
	// 使磁盘占用稳定在「最近 10 分钟原始 + 长期聚合」，同时刚写入的数据仍可按原始精度回看。
	rawKeepAfter = 10 * time.Minute
)

type TDB struct {
	dir string
	mu  sync.Mutex
	fh  map[string]*os.File // 已打开的原始片句柄
	cur string              // 当前原始片名
}

// NewTDB 打开（或创建）时序库目录。
func NewTDB(dir string) (*TDB, error) {
	d := filepath.Join(dir, "history")
	if err := os.MkdirAll(d, 0o755); err != nil {
		return nil, err
	}
	t := &TDB{dir: d, fh: map[string]*os.File{}}
	t.rotate(time.Now())
	return t, nil
}

func (t *TDB) Dir() string { return t.dir }

func (t *TDB) rotate(now time.Time) {
	name := fmt.Sprintf("raw-%s.jsonl", now.Format("20060102-15"))
	if name == t.cur {
		return
	}
	if f, ok := t.fh[t.cur]; ok {
		f.Close()
	}
	f, err := os.OpenFile(filepath.Join(t.dir, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	t.cur = name
	t.fh[name] = f
}

// Append 落盘一批样本（按当前小时片轮转）。
func (t *TDB) Append(samples []Sample) {
	if len(samples) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	last := samples[len(samples)-1]
	t.rotate(time.UnixMilli(last.TS))
	f := t.fh[t.cur]
	if f == nil {
		return
	}
	w := bufio.NewWriter(f)
	for _, s := range samples {
		rec := struct {
			TS       int64    `json:"ts"`
			Key      string   `json:"key"`
			Value    *float64 `json:"value"`
			Unit     string   `json:"unit"`
			Quality  string   `json:"quality"`
			Estimate bool     `json:"estimate,omitempty"`
			PID      int      `json:"pid,omitempty"`
		}{s.TS, s.MetricKey, s.Value, s.Unit, s.Quality, s.Estimate, 0}
		if s.Attribution != nil {
			rec.PID = s.Attribution.ProcessID
		}
		if b, err := json.Marshal(rec); err == nil {
			w.Write(b)
			w.WriteByte('\n')
		}
	}
	w.Flush()
}

// Query 查询一段历史：先查聚合片（覆盖范围内即返回 source="agg"），否则查原始片（source="raw"）。
// 返回的 warnings 如实说明「该区间无落盘数据」等情况，不静默截断（L.3）。
func (t *TDB) Query(key string, from, to int64, step int64) (pts []Point, src string, warnings []string) {
	if step <= 0 {
		step = defaultAggStepMs
	}
	t.mu.Lock()
	for name, f := range t.fh {
		f.Sync()
		_ = name
	}
	t.mu.Unlock()

	// 1) 聚合片：day 文件命名 agg-YYYYMMDD.jsonl
	days := daySpan(from, to)
	for _, d := range days {
		name := fmt.Sprintf("agg-%s.jsonl", d)
		recs, err := readRecords(filepath.Join(t.dir, name))
		if err != nil {
			continue
		}
		for _, r := range recs {
			if r.Key == key && r.TS >= from && r.TS <= to && r.Value != nil {
				pts = append(pts, Point{TS: r.TS, Avg: *r.Value, N: r.N})
			}
		}
	}
	if len(pts) > 0 {
		// 同一桶可能被多次压实追加（Compact 每分钟跑）：按 ts 去重取最后一条
		byTS := map[int64]Point{}
		for _, p := range pts {
			byTS[p.TS] = p
		}
		pts = pts[:0]
		for _, p := range byTS {
			pts = append(pts, p)
		}
		sort.Slice(pts, func(i, j int) bool { return pts[i].TS < pts[j].TS })
		return pts, "agg", nil
	}
	// 2) 原始片：raw-YYYYMMDD-HH.jsonl（可能跨多片）
	hours := hourSpan(from, to)
	var raw []Point
	for _, h := range hours {
		recs, err := readRecords(filepath.Join(t.dir, "raw-"+h+".jsonl"))
		if err != nil {
			continue
		}
		for _, r := range recs {
			if r.Key == key && r.TS >= from && r.TS <= to && r.Value != nil {
				raw = append(raw, Point{TS: r.TS, Avg: *r.Value, N: 1})
			}
		}
	}
	if len(raw) == 0 {
		return nil, "none", []string{"落盘库无该键该区间的数据（" + key + "）"}
	}
	// 原始高频按 step 分桶求均值（与内存环同口径）
	pts = bucketize(raw, step)
	return pts, "raw", nil
}

// Compact 把超过 1 小时的原始片压实为 5 分钟聚合片，并删除过期文件。
func (t *TDB) Compact(now time.Time) (compacted int, removed int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	entries, err := os.ReadDir(t.dir)
	if err != nil {
		return 0, 0
	}
	cutoffRaw := now.AddDate(0, 0, -rawRetentionDays)
	cutoffAgg := now.AddDate(0, 0, -aggRetentionDays)
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "raw-") && strings.HasSuffix(name, ".jsonl") {
			ts, ok := parseTime(name[4:len(name)-6], "20060102-15")
			if !ok {
				continue
			}
			if now.Sub(time.UnixMilli(ts)) < rawKeepAfter {
				continue // 最近 10 分钟保留原始精度
			}
			if time.UnixMilli(ts).Before(cutoffRaw) {
				os.Remove(filepath.Join(t.dir, name))
				removed++
				continue
			}
			compacted += t.compactShard(filepath.Join(t.dir, name), now)
			// 压实的可能正是当前写入片：关掉句柄并清 cur，下次 Append 会以同名新文件重开
			if name == t.cur {
				if f, ok := t.fh[name]; ok {
					f.Close()
					delete(t.fh, name)
				}
				t.cur = ""
			}
		}
		if strings.HasPrefix(name, "agg-") && strings.HasSuffix(name, ".jsonl") {
			ts, ok := parseTime(name[4:len(name)-6], "20060102")
			if !ok || time.UnixMilli(ts).Before(cutoffAgg) {
				os.Remove(filepath.Join(t.dir, name))
				removed++
			}
		}
	}
	return compacted, removed
}

func (t *TDB) compactShard(path string, now time.Time) int {
	recs, err := readRecords(path)
	if err != nil || len(recs) == 0 {
		return 0
	}
	byKey := map[string][]rec{}
	for _, r := range recs {
		byKey[r.Key] = append(byKey[r.Key], r)
	}
	day := time.UnixMilli(recs[0].TS).Format("20060102")
	aggPath := filepath.Join(t.dir, "agg-"+day+".jsonl")
	f, err := os.OpenFile(aggPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return 0
	}
	w := bufio.NewWriter(f)
	n := 0
	for key, list := range byKey {
		var sum, cnt float64
		var curBucket int64
		flush := func() {
			if cnt == 0 {
				return
			}
			w.WriteString(fmt.Sprintf(`{"ts":%d,"key":%q,"value":%g,"unit":"","quality":"available","n":%d}`+"\n",
				curBucket, key, sum/cnt, int(cnt)))
			n++
			sum, cnt = 0, 0
		}
		for _, r := range list {
			if r.Value == nil {
				continue
			}
			b := r.TS / defaultAggStepMs * defaultAggStepMs
			if b != curBucket {
				flush()
				curBucket = b
			}
			sum += *r.Value
			cnt++
		}
		flush()
	}
	w.Flush()
	f.Close()
	os.Remove(path)
	_ = now
	return n
}

type rec struct {
	TS      int64    `json:"ts"`
	Key     string   `json:"key"`
	Value   *float64 `json:"value"`
	Unit    string   `json:"unit"`
	Quality string   `json:"quality"`
	N       int      `json:"n"`
}

func readRecords(path string) ([]rec, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := []rec{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		if len(sc.Bytes()) == 0 {
			continue
		}
		var r rec
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			out = append(out, r)
		}
	}
	return out, sc.Err()
}

func bucketize(raw []Point, step int64) []Point {
	sort.Slice(raw, func(i, j int) bool { return raw[i].TS < raw[j].TS })
	var pts []Point
	var cur Point
	inited := false
	for _, p := range raw {
		b := p.TS / step * step
		if !inited || b != cur.TS {
			if inited {
				pts = append(pts, cur)
			}
			cur = Point{TS: b, Avg: p.Avg, N: 1}
			inited = true
		} else {
			cur.Avg = (cur.Avg*float64(cur.N) + p.Avg) / float64(cur.N+1)
			cur.N++
		}
	}
	if inited {
		pts = append(pts, cur)
	}
	return pts
}

func daySpan(from, to int64) []string {
	out := []string{}
	d := time.UnixMilli(from)
	end := time.UnixMilli(to)
	for !d.After(end) {
		out = append(out, d.Format("20060102"))
		d = d.AddDate(0, 0, 1)
	}
	return out
}

func hourSpan(from, to int64) []string {
	out := []string{}
	d := time.UnixMilli(from).Truncate(time.Hour)
	end := time.UnixMilli(to)
	for !d.After(end) {
		out = append(out, d.Format("20060102-15"))
		d = d.Add(time.Hour)
	}
	return out
}

func parseTime(s, layout string) (int64, bool) {
	t, err := time.ParseInLocation(layout, s, time.Local)
	if err != nil {
		return 0, false
	}
	return t.UnixMilli(), true
}

// Stats 落盘库概览（agent 快照与 /api/v1/alerts 的 links 用）。
func (t *TDB) Stats() map[string]any {
	t.mu.Lock()
	cur := t.cur
	t.mu.Unlock()
	entries, _ := os.ReadDir(t.dir)
	var raw, agg, bytes int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if fi, err := e.Info(); err == nil {
			bytes += fi.Size()
		}
		switch {
		case strings.HasPrefix(e.Name(), "raw-"):
			raw++
		case strings.HasPrefix(e.Name(), "agg-"):
			agg++
		}
	}
	return map[string]any{"dir": t.dir, "currentShard": cur, "rawShards": raw,
		"aggShards": agg, "bytes": bytes, "aggStepMs": defaultAggStepMs,
		"retentionDays": map[string]int{"raw": rawRetentionDays, "agg": aggRetentionDays}}
}
