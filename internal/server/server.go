// Package server：HTTP + WebSocket 服务（SRS 2.4 / 附录 G.1）。
// 端点与帧类型按 G.1；Sample/metricKey 按 G.2；agent 快照按 L.2/L.3。
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"pulsepro/internal/alerts"
	"pulsepro/internal/casts"
	"pulsepro/internal/cluster"
	"pulsepro/internal/model"
	"pulsepro/internal/provider"
	"pulsepro/web"
)

type Server struct {
	prov    provider.Provider
	store   *model.Store
	hub     *Hub
	token   string
	nodeID  string
	caps    model.CapabilityReport
	dataDir string
	tdb     *model.TDB          // 落盘时序库（M2 / §6.5）；nil = 未开
	engine  *alerts.Engine      // 告警引擎（M2 / 2.3）；nil = 未开
	agg     *cluster.Aggregator // 多机汇集（M5 / 2.6）；nil = 未开
	rec     *model.Sessions     // 会话录制（M6 / G.1 /api/v1/sessions）；nil = 未开
	casts   *casts.Store        // Pulse Cast 会话（M11/M12 / K.6）；nil = 未开
	shareMu sync.RWMutex
	share   map[string]int64 // 只读分享 token -> 过期 ms（G.1 /api/v1/auth）
	// M9（附录 H/I/J + G.1 补全）
	auditMu         sync.Mutex                  // audit.log 追加
	embedMu         sync.Mutex                  // embed 探测缓存
	embedCache      map[string]embedProbeCached // url -> 探测结果（60s）
	ctrlMu          sync.Mutex                  // 二次确认 token
	ctrlTokens      map[string]int64            // token -> 过期 ms
	desiredInterval atomic.Int64                // control set_interval 目标（0=未设置）
}

func New(prov provider.Provider, store *model.Store, hub *Hub, token, nodeID, dataDir string,
	tdb *model.TDB, engine *alerts.Engine, agg *cluster.Aggregator, rec *model.Sessions,
	castStore *casts.Store) *Server {
	s := &Server{prov: prov, store: store, hub: hub, token: token, nodeID: nodeID, dataDir: dataDir,
		tdb: tdb, engine: engine, agg: agg, rec: rec, casts: castStore, share: map[string]int64{},
		embedCache: map[string]embedProbeCached{}, ctrlTokens: map[string]int64{}}
	s.caps = model.CapabilityReport{
		Platform:      prov.Platform(),
		NodeID:        nodeID,
		KernelOrBuild: kernelOrBuild(),
		GeneratedAt:   time.Now().UnixMilli(),
		Entries:       prov.Capabilities(),
	}
	return s
}

func kernelOrBuild() string {
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		return strings.TrimSpace(string(b))
	}
	return runtime.GOOS + "/" + runtime.GOARCH
}

func (s *Server) authed(r *http.Request) bool {
	t := r.URL.Query().Get("token")
	if t == "" {
		t = r.Header.Get("X-Pulse-Token")
	}
	if t == s.token {
		return true
	}
	if t == "" {
		return false
	}
	s.shareMu.RLock()
	exp, ok := s.share[t]
	s.shareMu.RUnlock()
	return ok && exp > time.Now().UnixMilli()
}

func (s *Server) require(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authed(r) {
			writeJSON(w, 401, map[string]any{"status": "error", "error": "unauthorized", "errorType": "auth"})
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(web.FS()))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"status": "ok", "seq": s.store.Seq()})
	})
	mux.HandleFunc("/api/v1/capabilities", s.require(s.handleCapabilities))
	mux.HandleFunc("/api/v1/metrics", s.require(s.handleMetrics))
	mux.HandleFunc("/api/v1/history", s.require(s.handleHistory))
	mux.HandleFunc("/api/v1/processes", s.require(s.handleProcesses))
	mux.HandleFunc("/api/v1/process-history", s.require(s.handleProcessHistory))
	mux.HandleFunc("/api/v1/alerts", s.require(s.handleAlerts))
	mux.HandleFunc("/api/v1/history-db", s.require(s.handleHistoryDB))
	mux.HandleFunc("/api/v1/ingest", s.require(s.handleIngest))
	mux.HandleFunc("/api/v1/nodes", s.require(s.handleNodes))
	mux.HandleFunc("/api/v1/sessions", s.require(s.handleSessions))
	mux.HandleFunc("/api/v1/sessions/replay", s.require(s.handleSessionReplay))
	mux.HandleFunc("/api/v1/casts", s.require(s.handleCastsRoot))
	mux.HandleFunc("/api/v1/casts/", s.require(s.handleCastsSub))
	mux.HandleFunc("/api/v1/auth", s.handleAuth) // 签发只读分享链接（自身免鉴权）
	mux.HandleFunc("/api/v1/layouts", s.require(s.handleLayouts))
	mux.HandleFunc("/api/v1/export", s.require(s.handleExport))
	mux.HandleFunc("/api/v1/agent/snapshot", s.require(s.handleAgentSnapshot))
	mux.HandleFunc("/api/v1/embed/probe", s.require(s.handleEmbedProbe))
	mux.HandleFunc("/api/v1/embed/snapshot", s.require(s.handleEmbedSnapshot))
	mux.HandleFunc("/api/v1/embed/image", s.require(s.handleEmbedImage))
	mux.HandleFunc("/api/v1/embed/official", s.require(s.handleEmbedOfficial))
	mux.HandleFunc("/api/v1/control", s.require(s.handleControl))
	mux.HandleFunc("/ws/v1/stream", s.handleWS)
	return mux
}

// CapabilitiesSummary 启动横幅用（5 章：能力可查，缺失标「不可用」）。
func (s *Server) CapabilitiesSummary() (out struct {
	Kernel                          string
	Supported, Partial, Unsupported int
}) {
	out.Kernel = s.caps.KernelOrBuild
	for _, e := range s.caps.Entries {
		switch e.Support {
		case model.Supported:
			out.Supported++
		case model.Partial:
			out.Partial++
		default:
			out.Unsupported++
		}
	}
	return
}

func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.caps)
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	var keys []string
	if k := r.URL.Query().Get("keys"); k != "" {
		keys = strings.Split(k, ",")
	}
	writeJSON(w, 200, map[string]any{"status": "success", "ts": time.Now().UnixMilli(), "samples": s.store.Latest(keys)})
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	keys := strings.Split(q.Get("keys"), ",")
	now := time.Now().UnixMilli()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	step, _ := strconv.ParseInt(q.Get("step"), 10, 64)
	if from == 0 {
		from = now - 3600_000
	}
	if to == 0 {
		to = now
	}
	series := map[string][]model.Point{}
	src := map[string]string{}
	warnings := []string{}
	node := strings.TrimSpace(q.Get("node")) // §6.14④：node="" 本机 / "*" 全部 / 其余精确
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k != "" {
			pts := s.store.History(k, from, to, step)
			series[k] = pts
			src[k] = "ring"
			// M2（§6.5）：内存环只覆盖 ~1h，区间更早的部分回落落盘库（agg 5min 桶优先）
			if len(pts) == 0 && s.tdb != nil {
				dpts, dsrc, warn := s.tdb.Query(k, from, to, step, node)
				if len(dpts) > 0 {
					series[k], src[k] = dpts, dsrc
				}
				warnings = append(warnings, warn...)
			}
		}
	}
	writeJSON(w, 200, map[string]any{"status": "success", "from": from, "to": to, "step": step,
		"series": series, "source": src, "warnings": warnings})
}

func (s *Server) handleProcesses(w http.ResponseWriter, r *http.Request) {
	procs := s.store.Processes()
	writeJSON(w, 200, map[string]any{"status": "success", "total": len(procs), "processes": procs})
}

// handleProcessHistory 每进程归因历史（2.2 堆叠面积图 / §6.11：真实历史，不用快照分带冒充）。
// 参数：key（默认 process.cpu.util）、from/to/step、limit（Top N，按最新值）。
func (s *Server) handleProcessHistory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	key := q.Get("key")
	if key == "" {
		key = "process.cpu.util"
	}
	now := time.Now().UnixMilli()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	step, _ := strconv.ParseInt(q.Get("step"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if from == 0 {
		from = now - 300_000
	}
	if to == 0 {
		to = now
	}
	if step <= 0 {
		step = 1000
	}
	if limit <= 0 {
		limit = 8
	}
	series := s.store.ProcHistory(key, from, to, step, limit)
	writeJSON(w, 200, map[string]any{
		"status": "success", "key": key, "from": from, "to": to, "step": step,
		"availableKeys": s.store.ProcKeys(),
		"series":        series,
		"estimate":      len(series) > 0 && series[0].Estimate,
	})
}

// handleAlerts 告警接口（2.3 / L.3 alerts）：GET 活动+最近+规则；POST ?action=mute|unmute&id=。
func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil {
		writeJSON(w, 200, map[string]any{"status": "success", "enabled": false,
			"active": []model.Alert{}, "recent": []model.Alert{}, "rules": []alerts.Rule{}})
		return
	}
	switch r.Method {
	case http.MethodPost:
		q := r.URL.Query()
		id := q.Get("id")
		on := q.Get("action") != "unmute"
		if id == "" {
			writeJSON(w, 400, map[string]any{"status": "error", "error": "id required"})
			return
		}
		s.engine.Mute(id, on)
		writeJSON(w, 200, map[string]any{"status": "success", "id": id, "muted": on})
	default:
		writeJSON(w, 200, map[string]any{
			"status": "success", "enabled": true,
			"active": s.engine.Active(), "recent": s.engine.Recent(50),
			"rules": s.engine.Rules(), "stats": s.engine.Stats(),
		})
	}
}

// handleHistoryDB 落盘时序库概览与查询（2.7 历史回看；环外区间由此取）。
func (s *Server) handleHistoryDB(w http.ResponseWriter, r *http.Request) {
	if s.tdb == nil {
		writeJSON(w, 200, map[string]any{"status": "success", "enabled": false})
		return
	}
	q := r.URL.Query()
	key := strings.TrimSpace(q.Get("key"))
	if key == "" {
		writeJSON(w, 200, map[string]any{"status": "success", "enabled": true, "stats": s.tdb.Stats()})
		return
	}
	now := time.Now().UnixMilli()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	step, _ := strconv.ParseInt(q.Get("step"), 10, 64)
	if from == 0 {
		from = now - 86_400_000
	}
	if to == 0 {
		to = now
	}
	pts, src, warn := s.tdb.Query(key, from, to, step, strings.TrimSpace(q.Get("node")))
	writeJSON(w, 200, map[string]any{"status": "success", "key": key, "source": src,
		"from": from, "to": to, "step": step, "points": pts, "warnings": warn, "stats": s.tdb.Stats()})
}

// handleIngest：对端节点推送每拍快照（M5 push 模式，2.6）。
func (s *Server) handleIngest(w http.ResponseWriter, r *http.Request) {
	if s.agg == nil {
		writeJSON(w, 200, map[string]any{"status": "success", "aggregator": false})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"status": "error", "error": "method"})
		return
	}
	var body struct {
		NodeID    string              `json:"nodeId"`
		Platform  string              `json:"platform"`
		Kernel    string              `json:"kernelOrBuild"`
		Samples   []model.Sample      `json:"samples"`
		Processes []model.ProcessInfo `json:"processes"`
		Alerts    *int                `json:"alerts"`
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if json.Unmarshal(b, &body) != nil || body.NodeID == "" {
		writeJSON(w, 400, map[string]any{"status": "error", "error": "bad ingest body"})
		return
	}
	s.agg.Ingest(body.NodeID, body.Platform, body.Kernel, body.Samples, body.Processes, body.Alerts)
	writeJSON(w, 200, map[string]any{"status": "success", "node": body.NodeID, "samples": len(body.Samples)})
}

// handleNodes：多机节点列表 / 手动添加 / 删除（G.1 /api/v1/nodes；2.6）。
func (s *Server) handleNodes(w http.ResponseWriter, r *http.Request) {
	if s.agg == nil {
		writeJSON(w, 200, map[string]any{"status": "success", "enabled": false, "nodes": []any{}})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, map[string]any{"status": "success", "enabled": true,
			"self": s.nodeID, "nodes": s.agg.Snapshot()})
	case http.MethodPost:
		var body struct {
			URL    string `json:"url"`
			NodeID string `json:"nodeId"`
			Token  string `json:"token"`
		}
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		json.Unmarshal(b, &body)
		if body.URL == "" {
			writeJSON(w, 400, map[string]any{"status": "error", "error": "url required"})
			return
		}
		n := s.agg.UpsertManual(body.NodeID, body.URL, "pull", body.Token)
		writeJSON(w, 200, map[string]any{"status": "success", "node": n.NodeID, "url": n.URL})
	case http.MethodDelete:
		key := r.URL.Query().Get("node") + "@" + r.URL.Query().Get("url")
		writeJSON(w, 200, map[string]any{"status": "success", "removed": s.agg.Remove(key)})
	default:
		writeJSON(w, 405, map[string]any{"status": "error", "error": "method"})
	}
}

// handleAuth：签发带过期时间的只读分享 token（2.4「只读分享链接带过期时间」）。
func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	ttl := 3600
	purpose := "share"
	if r.Method == http.MethodPost {
		var body struct {
			TTLs    int    `json:"ttlS"`
			Purpose string `json:"purpose"`
		}
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		json.Unmarshal(b, &body)
		if body.TTLs > 0 {
			ttl = body.TTLs
		}
		if body.Purpose == "control" {
			purpose = "control"
			ttl = 60 // 二次确认 token 短命（G.1）
		}
	}
	b := make([]byte, 8)
	rand.Read(b)
	tok := hex.EncodeToString(b)
	exp := time.Now().UnixMilli() + int64(ttl)*1000
	s.shareMu.Lock()
	s.share[tok] = exp
	s.shareMu.Unlock()
	if purpose == "control" {
		s.IssueControlToken(tok, exp)
	}
	writeJSON(w, 200, map[string]any{"status": "success", "token": tok, "role": purpose,
		"expiresAt": exp, "ttlS": ttl})
}

// handleSessions：会话录制与回放（G.1 /api/v1/sessions；M6）。
// GET=列表（含 current）；POST=新开录制；DELETE ?id==删；回放数据走 /api/v1/sessions/replay?id=。
func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	if s.rec == nil {
		writeJSON(w, 200, map[string]any{"status": "success", "enabled": false,
			"sessions": []any{}, "current": ""})
		return
	}
	switch r.Method {
	case http.MethodGet:
		kd, mk := s.rec.Retention()
		writeJSON(w, 200, map[string]any{"status": "success", "enabled": true,
			"current": s.rec.Current(), "sessions": s.rec.List(),
			"retention": map[string]int{"keepDays": kd, "maxKeep": mk}})
	case http.MethodPost:
		writeJSON(w, 200, map[string]any{"status": "success", "current": s.rec.New()})
	case http.MethodDelete:
		writeJSON(w, 200, map[string]any{"status": "success",
			"removed": s.rec.Delete(r.URL.Query().Get("id"))})
	default:
		writeJSON(w, 405, map[string]any{"status": "error", "error": "method"})
	}
}

func (s *Server) handleSessionReplay(w http.ResponseWriter, r *http.Request) {
	if s.rec == nil {
		writeJSON(w, 404, map[string]any{"status": "error", "error": "recording off"})
		return
	}
	meta, samples, procs, alerts, err := s.rec.ReplayData(r.URL.Query().Get("id"))
	if err != nil {
		writeJSON(w, 404, map[string]any{"status": "error", "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"status": "success", "meta": meta,
		"samples": samples, "procs": procs, "alerts": alerts})
}

// handleLayouts：GET 列表（内嵌默认 + 数据目录）、POST 保存、DELETE 删除（G.1）。
func (s *Server) handleLayouts(w http.ResponseWriter, r *http.Request) {
	dir := filepath.Join(s.dataDir, "layouts")
	os.MkdirAll(dir, 0o755)
	switch r.Method {
	case http.MethodGet:
		// GET ?name=<file.json>：取单个布局 JSON 全文（数据目录优先，内嵌兜底；B.6 导入/切换用）
		if name := r.URL.Query().Get("name"); name != "" {
			base := filepath.Base(name)
			if b, err := os.ReadFile(filepath.Join(dir, base)); err == nil {
				w.Header().Set("Content-Type", "application/json")
				w.Write(b)
				return
			}
			if b, err := fs.ReadFile(web.FS(), "layouts/"+base); err == nil {
				w.Header().Set("Content-Type", "application/json")
				w.Write(b)
				return
			}
			writeJSON(w, 404, map[string]any{"status": "error", "error": "layout not found"})
			return
		}
		var names []string
		seen := map[string]bool{}
		if ents, err := fs.ReadDir(web.FS(), "layouts"); err == nil {
			for _, e := range ents {
				names = append(names, "layouts/"+e.Name())
				seen[e.Name()] = true
			}
		}
		if ents, err := os.ReadDir(dir); err == nil {
			for _, e := range ents {
				if !seen[e.Name()] {
					names = append(names, "data:"+e.Name())
				}
			}
		}
		sort.Strings(names)
		writeJSON(w, 200, map[string]any{"status": "success", "layouts": names})
	case http.MethodPost:
		name := r.URL.Query().Get("name")
		if name == "" {
			name = fmt.Sprintf("layout-%d", time.Now().Unix())
		}
		name = strings.TrimSuffix(filepath.Base(name), ".json") + ".json"
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if !json.Valid(body) {
			writeJSON(w, 400, map[string]any{"status": "error", "error": "invalid json"})
			return
		}
		// I.4 / J.7：布局 v2 字段缺省补齐（security.embed / flair.barTexture / 嵌入组件 embed）
		body = normalizeLayout(body)
		os.WriteFile(filepath.Join(dir, name), body, 0o644)
		s.audit("layout_save", map[string]any{"name": name, "bytes": len(body)})
		writeJSON(w, 200, map[string]any{"status": "success", "saved": name})
	case http.MethodDelete:
		name := filepath.Base(r.URL.Query().Get("name"))
		os.Remove(filepath.Join(dir, name))
		writeJSON(w, 200, map[string]any{"status": "success", "deleted": name})
	default:
		writeJSON(w, 405, map[string]any{"status": "error", "error": "method"})
	}
}

// handleExport：CSV / JSON 历史导出（G.1；缺失值 CSV 用 nan）。
func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	keys := strings.Split(q.Get("keys"), ",")
	now := time.Now().UnixMilli()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	step, _ := strconv.ParseInt(q.Get("step"), 10, 64)
	if from == 0 {
		from = now - 3600_000
	}
	if to == 0 {
		to = now
	}
	if step <= 0 {
		step = 1000
	}
	format := q.Get("format")
	if format == "" {
		format = "csv"
	}
	if format == "prometheus" {
		s.writePrometheus(w, keys, from, to, step)
		return
	}
	if format == "pdf" {
		s.writePDFReport(w, keys)
		return
	}
	w.Header().Set("Content-Disposition", "attachment; filename=pulse-export."+format)
	if format == "json" {
		series := map[string][]model.Point{}
		for _, k := range keys {
			series[strings.TrimSpace(k)] = s.store.History(strings.TrimSpace(k), from, to, step)
		}
		writeJSON(w, 200, map[string]any{"status": "success", "series": series})
		return
	}
	w.Header().Set("Content-Type", "text/csv")
	fmt.Fprintf(w, "ts,metric_key,value,unit\n")
	for _, k := range keys {
		k = strings.TrimSpace(k)
		latest := s.store.Latest([]string{k})
		unit := ""
		if len(latest) > 0 {
			unit = latest[0].Unit
		}
		for _, pt := range s.store.History(k, from, to, step) {
			fmt.Fprintf(w, "%d,%s,%g,%s\n", pt.TS, k, pt.Avg, unit)
		}
	}
}

// handleAgentSnapshot：一键快照（L.2/L.3，默认 compact）。
func (s *Server) handleAgentSnapshot(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	compact := q.Get("compact") != "0"
	maxItems := 20
	if m, err := strconv.Atoi(q.Get("maxItems")); err == nil && m > 0 && m <= 200 {
		maxItems = m
	}
	latest := s.store.Latest(nil)
	metrics := map[string]any{}
	for _, sm := range latest {
		metrics[sm.MetricKey] = map[string]any{
			"value": sm.Value, "unit": sm.Unit, "quality": sm.Quality,
			"source": sm.Source, "estimate": sm.Estimate, "ts": sm.TS,
		}
	}
	procs := s.store.Processes()
	topProcs := procs
	if len(topProcs) > maxItems {
		topProcs = topProcs[:maxItems]
	}
	sup, part, unsup := 0, 0, 0
	for _, e := range s.caps.Entries {
		switch e.Support {
		case model.Supported:
			sup++
		case model.Partial:
			part++
		default:
			unsup++
		}
	}
	capEntries := s.caps.Entries
	if compact && len(capEntries) > maxItems {
		capEntries = capEntries[:maxItems]
	}
	// 告警段（L.3 alerts：活动告警、分级、持续时间、静音状态、最近事件）
	alertSec := map[string]any{"enabled": s.engine != nil}
	if s.engine != nil {
		alertSec["active"] = s.engine.Active()
		alertSec["stats"] = s.engine.Stats()
	}
	histSec := map[string]any{"ringCapacity": 3600, "enabled": s.tdb != nil}
	if s.tdb != nil {
		histSec["db"] = s.tdb.Stats()
	}
	data := map[string]any{
		"meta": map[string]any{
			"schemaVersion": 1, "generatedAt": time.Now().UnixMilli(),
			"platform": s.caps.Platform, "nodeId": s.nodeID, "seq": s.store.Seq(),
			"kernelOrBuild": s.caps.KernelOrBuild, "compact": compact,
		},
		"capabilities": map[string]any{
			"total": len(s.caps.Entries), "supported": sup, "partial": part, "unsupported": unsup,
			"entries": capEntries,
		},
		"metrics":   metrics,
		"processes": map[string]any{"total": len(procs), "top": topProcs},
		"alerts":    alertSec,
		"casts":     s.castsSection(maxItems),
		"history":   histSec,
		"layouts":   map[string]any{"embedded": true, "dir": s.dataDir},
		"links": map[string]any{
			"history":        "/api/v1/history",
			"historyDb":      "/api/v1/history-db",
			"processes":      "/api/v1/processes",
			"processHistory": "/api/v1/process-history",
			"alerts":         "/api/v1/alerts",
			"export":         "/api/v1/export",
		},
	}
	writeJSON(w, 200, map[string]any{"status": "success", "data": data, "warnings": []string{}, "truncated": compact})
}

// handleWS：/ws/v1/stream，握手带 Token（G.1）。
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	if !s.authed(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ws, err := upgradeWS(w, r)
	if err != nil {
		return
	}
	c := &Client{ws: ws, hub: s.hub, send: make(chan []byte, 64), keys: map[string]bool{}, closed: make(chan struct{})}
	s.hub.Add(c)

	// hello 帧
	hello, _ := json.Marshal(map[string]any{
		"type": "hello", "nodeId": s.nodeID, "platform": s.caps.Platform,
		"seq": s.store.Seq(), "ts": time.Now().UnixMilli(),
		"capabilitiesVersion": s.caps.GeneratedAt,
	})
	select {
	case c.send <- hello:
	default:
	}
	// capabilities 帧（G.1 / N7）：连接即推全量能力清单；变更时经 hub.Broadcast 推送
	capsMsg, _ := json.Marshal(map[string]any{"type": "capabilities", "ts": time.Now().UnixMilli(), "caps": s.caps})
	select {
	case c.send <- capsMsg:
	default:
	}
	// K.6 cast_hello：连接即推最近活跃 cast（同连接/同鉴权）
	if hellos := s.castHelloFrames(); len(hellos) > 0 {
		for _, b := range hellos {
			select {
			case c.send <- b:
			default:
			}
		}
	}

	// 发送循环
	go func() {
		for {
			select {
			case <-c.closed:
				ws.writeFrame(8, nil)
				ws.Close()
				return
			case msg, ok := <-c.send:
				if !ok {
					return
				}
				dbg("ws send %d bytes", len(msg))
				if err := ws.writeText(msg); err != nil {
					log.Printf("ws send err: %v", err)
					return
				}
			}
		}
	}()

	// 接收循环：subscribe / unsubscribe / ping
	_, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		<-c.closed
		cancel()
	}()
	go func() {
		for {
			op, payload, err := ws.ReadFrame()
			if err != nil {
				dbg("ws read end: %v", err)
				s.hub.Remove(c)
				close(c.send)
				return
			}
			dbg("wsframe op=%d len=%d", op, len(payload))
			switch op {
			case 8: // close
				s.hub.Remove(c)
				close(c.send)
				return
			case 9: // ping -> pong
				ws.writeFrame(10, payload)
			case 1:
				var msg struct {
					Type       string   `json:"type"`
					Keys       []string `json:"keys"`
					IntervalMs int      `json:"intervalMs"`
					CastID     string   `json:"castId"`
					LastSeq    uint64   `json:"lastSeq"`
				}
				if json.Unmarshal(payload, &msg) != nil {
					em, _ := json.Marshal(map[string]any{"type": "error", "code": "bad_json",
						"message": string(minB(payload, 200))})
					select {
					case c.send <- em:
					default:
					}
					continue
				}
				switch msg.Type {
				case "subscribe":
					c.subscribe(msg.Keys)
					ack, _ := json.Marshal(map[string]any{"type": "subscribed", "keys": msg.Keys, "intervalMs": msg.IntervalMs})
					select {
					case c.send <- ack:
						dbg("ws ack queued: %s", string(ack))
					default:
						dbg("ws ack DROPPED (send full)")
					}
				case "unsubscribe":
					c.unsubscribe()
					ack, _ := json.Marshal(map[string]any{"type": "unsubscribed", "keys": msg.Keys, "intervalMs": msg.IntervalMs})
					select {
					case c.send <- ack:
						dbg("ws ack queued: %s", string(ack))
					default:
						dbg("ws ack DROPPED (send full)")
					}
				case "ping":
					ws.writeText([]byte(`{"type":"pong"}`))
				case "cast_ack":
					// K.4：断连重连按 seq 增量补帧；补不上 → cast_gap「已丢弃」
					s.castAckReplay(c, ws, msg.CastID, msg.LastSeq)
				default:
					em, _ := json.Marshal(map[string]any{"type": "error", "code": "unknown_type",
						"message": msg.Type})
					select {
					case c.send <- em:
					default:
					}
				}
			}
		}
	}()
}
