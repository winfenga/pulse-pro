// agent.go：M13 agent 快照层全套 + M14 MCP 工具集/resources + audit tail（SRS L.2-L.4 / N8 / K）。
//
//   - scope：metrics:read / processes:read / alerts:read / casts:read / layouts:read /
//     diagnostics:read / history:read；**默认只开 metrics + capabilities**（L.2 默认拒绝）。
//   - fields：字段级裁剪（"section" 或 "section.field"，两层）。
//   - sinceSeq：增量口径——metrics 仅 ts ≥ sinceSeq；casts 仅 startedAt ≥ sinceSeq。
//   - nextCursor：top/caps/casts 超 maxItems 截断时给 base64url {"off":N}；?cursor= 续页。
//   - 信封：{status, data, warnings, infos, truncated, nextCursor, seq, schemaVersion}（N8）。
//   - agent_token：与主 token 并列的 agent 专用凭证（-agent-token）；每次调用进 audit.log。
//   - MCP：POST /api/v1/mcp JSON-RPC 2.0（tools/list、tools/call 八工具、resources/list、resources/read）。
//   - audit tail：GET /api/v1/audit?limit=（agent_audit_panel 组件数据源，M14）。
package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ── scope / fields 解析 ────────────────────────────────────────────────

var agentScopeAll = []string{"metrics", "processes", "alerts", "casts", "layouts", "diagnostics", "history"}

func parseScope(q string) []string {
	out := []string{"metrics"} // 默认 metrics + capabilities（capabilities 恒开）
	for _, p := range strings.Split(q, ",") {
		p = strings.TrimSpace(p)
		p = strings.TrimSuffix(p, ":read")
		if p == "" || p == "metrics" || p == "capabilities" {
			continue
		}
		for _, a := range agentScopeAll {
			if a == p && !containsStr(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func parseFields(q string) []string {
	var out []string
	for _, p := range strings.Split(q, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// trimSectionFields：fields 形如 "metrics.value" → 段内 map 对象只留白名单字段（两层）。
func trimSectionFields(sec any, name string, fields []string) any {
	var subs []string
	for _, f := range fields {
		if strings.HasPrefix(f, name+".") {
			subs = append(subs, strings.TrimPrefix(f, name+"."))
		}
	}
	if len(subs) == 0 {
		return sec
	}
	m, ok := sec.(map[string]any)
	if !ok {
		return sec
	}
	// metrics 是 key→对象；其余段对象直接裁
	out := map[string]any{}
	for k, v := range m {
		om, ok2 := v.(map[string]any)
		if !ok2 {
			out[k] = v
			continue
		}
		nv := map[string]any{}
		for _, sk := range subs {
			if x, ok3 := om[sk]; ok3 {
				nv[sk] = x
			}
		}
		out[k] = nv
	}
	return out
}

func trimTopSections(data map[string]any, fields []string) map[string]any {
	if len(fields) == 0 {
		return data
	}
	out := map[string]any{}
	for k, v := range data {
		if k == "meta" {
			out[k] = v
			continue
		}
		if containsStr(fields, k) {
			out[k] = v
			continue
		}
		hasSub := false
		for _, f := range fields {
			if strings.HasPrefix(f, k+".") {
				hasSub = true
				break
			}
		}
		if hasSub {
			out[k] = trimSectionFields(v, k, fields)
		}
	}
	return out
}

// ── 快照构造（REST 与 MCP 共用） ────────────────────────────────────────

type snapOpts struct {
	compact  bool
	maxItems int
	scope    []string
	fields   []string
	sinceSeq int64
	cursor   int // 截断续页偏移
}

func (s *Server) buildSnapshot(o snapOpts) (data map[string]any, infos, warns []string, truncated bool, nextCursor string) {
	secs := map[string]bool{}
	for _, x := range o.scope {
		secs[x] = true
	}
	// metrics
	metrics := map[string]any{}
	mAll := 0
	if secs["metrics"] {
		for _, sm := range s.store.Latest(nil) {
			mAll++
			if o.sinceSeq > 0 && sm.TS < o.sinceSeq {
				continue
			}
			metrics[sm.MetricKey] = map[string]any{
				"value": sm.Value, "unit": sm.Unit, "quality": sm.Quality,
				"source": sm.Source, "estimate": sm.Estimate, "ts": sm.TS,
			}
		}
	}
	infos = append(infos, fmt.Sprintf("metrics：%d 键最新读数（sinceSeq=%d 过滤后 %d）", mAll, o.sinceSeq, len(metrics)))
	// processes
	procSec := map[string]any{"enabled": true}
	procs := s.store.Processes()
	top := procs
	truncP := false
	if len(procs) > o.cursor+o.maxItems {
		top = procs[o.cursor : o.cursor+o.maxItems]
		truncP = true
	} else if o.cursor > 0 {
		if o.cursor < len(procs) {
			top = procs[o.cursor:]
		} else {
			top = nil
		}
	}
	procSec["total"] = len(procs)
	procSec["top"] = top
	procSec["cursorOff"] = o.cursor
	truncated = truncated || truncP
	if secs["processes"] {
		procSec["note"] = fmt.Sprintf("top %d/%d（按 CPU%%）", len(top), len(procs))
	}
	infos = append(infos, fmt.Sprintf("processes：共 %d 进程", len(procs)))
	// alerts
	alertSec := map[string]any{"enabled": s.engine != nil}
	if s.engine != nil {
		act := s.engine.Active()
		alertSec["active"] = act
		alertSec["stats"] = s.engine.Stats()
		infos = append(infos, fmt.Sprintf("alerts：活动 %d 条", len(act)))
	}
	// casts
	castSec := s.castsSectionRaw(o)
	if secs["casts"] {
		infos = append(infos, fmt.Sprintf("casts：%v", castSec["summary"]))
	}
	// history / layouts / diagnostics
	histSec := map[string]any{"ringCapacity": 3600, "enabled": s.tdb != nil}
	if s.tdb != nil {
		histSec["db"] = s.tdb.Stats()
	}
	layoutSec := map[string]any{"embedded": true, "dir": s.dataDir}
	diagSec := s.diagnosticsSection()
	data = map[string]any{
		"meta": map[string]any{
			"schemaVersion": 1, "generatedAt": time.Now().UnixMilli(),
			"platform": s.caps.Platform, "nodeId": s.nodeID, "seq": s.store.Seq(),
			"kernelOrBuild": s.caps.KernelOrBuild, "compact": o.compact,
			"scope": strings.Join(o.scope, ","), "sinceSeq": o.sinceSeq, "cursor": o.cursor,
		},
		"capabilities": map[string]any{ // 恒开（L.2）
			"total": len(s.caps.Entries),
			"entries": func() any {
				if o.compact && len(s.caps.Entries) > o.maxItems {
					truncated = true
					return s.caps.Entries[:o.maxItems]
				}
				return s.caps.Entries
			}(),
		},
	}
	if secs["metrics"] {
		data["metrics"] = metrics
	}
	if secs["processes"] {
		data["processes"] = procSec
	}
	if secs["alerts"] {
		data["alerts"] = alertSec
	}
	if secs["casts"] {
		data["casts"] = castSec
	}
	if secs["history"] {
		data["history"] = histSec
	}
	if secs["layouts"] {
		data["layouts"] = layoutSec
	}
	if secs["diagnostics"] {
		data["diagnostics"] = diagSec
	}
	data["links"] = map[string]any{
		"history": "/api/v1/history", "historyDb": "/api/v1/history-db",
		"processes": "/api/v1/processes", "processHistory": "/api/v1/process-history",
		"alerts": "/api/v1/alerts", "export": "/api/v1/export",
		"castReplay": "/api/v1/casts/<id>", "mcp": "/api/v1/mcp",
	}
	// 字段裁剪（fields 非空时）
	data = trimTopSections(data, o.fields)
	// 默认拒绝提示
	if !containsStr(parseScope(""), "processes") && len(o.scope) == 1 {
		warns = append(warns, "scope 默认拒绝：仅 metrics+capabilities；其余段需显式 scope（L.2）")
	}
	if truncated {
		off := o.cursor + o.maxItems
		nc := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"off":%d}`, off)))
		nextCursor = nc
		warns = append(warns, fmt.Sprintf("截断：maxItems=%d；续页 ?cursor=%s", o.maxItems, nc))
	}
	return data, infos, warns, truncated, nextCursor
}

func (s *Server) castsSectionRaw(o snapOpts) map[string]any {
	if s.casts == nil {
		return map[string]any{"count": 0, "enabled": false}
	}
	list := s.casts.List()
	total := len(list)
	var kept []map[string]any
	running := 0
	for _, c := range list {
		if o.sinceSeq > 0 {
			if st, ok := c["startedAt"].(int64); ok && st < o.sinceSeq {
				continue
			}
		}
		if v, ok := c["state"].(string); ok && v == "running" {
			running++
		}
		kept = append(kept, c)
	}
	trimmed := false
	if len(kept) > o.cursor+o.maxItems {
		kept = kept[o.cursor : o.cursor+o.maxItems]
		trimmed = true
	} else if o.cursor > 0 && o.cursor < len(kept) {
		kept = kept[o.cursor:]
	}
	return map[string]any{
		"count": total, "enabled": true, "running": running, "items": kept,
		"summary":    fmt.Sprintf("总 %d · running %d · 返回 %d", total, running, len(kept)),
		"replayLink": "/api/v1/casts/<id>", "truncated": trimmed,
	}
}

// diagnosticsSection：embed 探测缓存 + 降级链 + 控制审计尾（L.3 语义摘要口径）。
func (s *Server) diagnosticsSection() map[string]any {
	s.embedMu.Lock()
	emb := map[string]any{}
	for u, c := range s.embedCache {
		emb[u] = map[string]any{"status": c.info.Status, "mode": c.info.SuggestedMode, "note": c.info.Note}
	}
	s.embedMu.Unlock()
	return map[string]any{
		"embedProbes":  emb,
		"degradeChain": []string{"webview", "snapshot", "official"},
		"auditTail":    s.auditTail(5),
	}
}

// ── REST：/api/v1/agent/snapshot（v2 信封） ─────────────────────────────

func (s *Server) handleAgentSnapshot(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// agent_token 与主 token 并列（M13）
	agentTok := q.Get("agent_token") != "" && q.Get("agent_token") == s.agentTok
	if !agentTok && !s.authed(r) {
		writeJSON(w, 401, map[string]any{"status": "error", "error": "unauthorized", "errorType": "auth"})
		return
	}
	o := snapOpts{compact: q.Get("compact") != "0", maxItems: 20,
		scope: parseScope(q.Get("scope")), fields: parseFields(q.Get("fields")),
		sinceSeq: int64(parseIntDefault(q.Get("sinceSeq"), 0)), cursor: parseIntDefault(q.Get("cursor"), 0)}
	if m := parseIntDefault(q.Get("maxItems"), 0); m > 0 && m <= 200 {
		o.maxItems = m
	}
	data, infos, warns, trunc, nc := s.buildSnapshot(o)
	s.audit("agent_snapshot", map[string]any{
		"scope": strings.Join(o.scope, ","), "fields": strings.Join(o.fields, ","),
		"maxItems": o.maxItems, "sinceSeq": o.sinceSeq, "cursor": o.cursor,
		"agentToken": agentTok, "truncated": trunc,
	})
	writeJSON(w, 200, map[string]any{
		"status": "success", "data": data, "warnings": warns, "infos": infos,
		"truncated": trunc, "nextCursor": nc, "seq": s.store.Seq(), "schemaVersion": 1,
	})
}

func parseIntDefault(s string, def int) int {
	if s == "" {
		return def
	}
	if v, err := strconv.Atoi(s); err == nil {
		return v
	}
	return def
}

// ── audit tail（GET /api/v1/audit?limit=） ──────────────────────────────

func (s *Server) auditTail(limit int) []map[string]any {
	b, err := os.ReadFile(filepath.Join(s.dataDir, "audit.log"))
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil {
			out = append(out, m)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	limit := parseIntDefault(r.URL.Query().Get("limit"), 50)
	writeJSON(w, 200, map[string]any{"status": "success", "entries": s.auditTail(limit)})
}

// ── M14：MCP JSON-RPC 2.0（/api/v1/mcp） ───────────────────────────────

var mcpTools = []map[string]any{
	{"name": "pulse.get_snapshot", "description": "一键 agent 快照（scope/fields/sinceSeq/compact 可裁；默认 metrics+capabilities）",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
			"compact": map[string]any{"type": "boolean"}, "maxItems": map[string]any{"type": "integer"},
			"scope": map[string]any{"type": "string"}, "fields": map[string]any{"type": "string"},
			"sinceSeq": map[string]any{"type": "integer"}, "cursor": map[string]any{"type": "string"}}}},
	{"name": "pulse.get_metrics", "description": "最新读数（keys 可选）",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
			"keys": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}}},
	{"name": "pulse.get_history", "description": "历史序列（key + from/to ms + step）",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
			"key": map[string]any{"type": "string"}, "from": map[string]any{"type": "integer"},
			"to": map[string]any{"type": "integer"}, "step": map[string]any{"type": "integer"}}}},
	{"name": "pulse.get_processes", "description": "进程表 Top N（按 CPU%）",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
			"top": map[string]any{"type": "integer"}}}},
	{"name": "pulse.get_alerts", "description": "活动告警 + 分级 + 人话解释",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
	{"name": "pulse.get_casts", "description": "cast 会话摘要（castId/tag/PID/进度/quality/exitCode/droppedBytes）",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
			"limit": map[string]any{"type": "integer"}}}},
	{"name": "pulse.get_capabilities", "description": "能力清单（supported/partial/unsupported + source/note）",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
	{"name": "pulse.explain", "description": "语义摘要：人话结论 + 关键数值 + 原因（先 summary 后 detail）",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
			"target": map[string]any{"type": "string", "description": "metricKey 或问题串"}}}},
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      any             `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if r.Method == http.MethodPost {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	respond := func(result any) {
		writeJSON(w, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
	switch req.Method {
	case "tools/list":
		respond(map[string]any{"tools": mcpTools})
	case "resources/list":
		respond(map[string]any{"resources": []map[string]any{
			{"uri": "pulse://nodes/" + s.nodeID + "/snapshot", "name": "node snapshot", "mimeType": "application/json"},
			{"uri": "pulse://capabilities", "name": "capabilities", "mimeType": "application/json"},
			{"uri": "pulse://casts", "name": "cast 会话摘要", "mimeType": "application/json"},
		}})
	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		_ = json.Unmarshal(req.Params, &p)
		switch {
		case strings.HasSuffix(p.URI, "/snapshot"):
			o := snapOpts{compact: true, maxItems: 20, scope: parseScope(""), fields: nil}
			data, _, _, _, _ := s.buildSnapshot(o)
			respond(map[string]any{"contents": []map[string]any{{"uri": p.URI, "mimeType": "application/json", "text": jsonStr(data)}}})
		case p.URI == "pulse://capabilities":
			respond(map[string]any{"contents": []map[string]any{{"uri": p.URI, "mimeType": "application/json", "text": jsonStr(s.caps.Entries)}}})
		case p.URI == "pulse://casts":
			list := map[string]any{"count": 0}
			if s.casts != nil {
				l := s.casts.List()
				list = map[string]any{"count": len(l), "items": l}
			}
			respond(map[string]any{"contents": []map[string]any{{"uri": p.URI, "mimeType": "application/json", "text": jsonStr(list)}}})
		default:
			respond(map[string]any{"contents": []map[string]any{}})
		}
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		text, isErr := s.mcpCall(p.Name, p.Arguments)
		respond(map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isErr})
	default:
		respond(map[string]any{"error": "method not found", "method": req.Method})
	}
}

func jsonStr(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (s *Server) mcpCall(name string, args map[string]any) (string, bool) {
	switch name {
	case "pulse.get_snapshot":
		o := snapOpts{compact: true, maxItems: 20, scope: parseScope("")}
		if b, ok := args["compact"].(bool); ok {
			o.compact = b
		}
		if n := parseIntDefault(anyStr(args["maxItems"]), 0); n > 0 && n <= 200 {
			o.maxItems = n
		}
		if str := anyStr(args["scope"]); str != "" {
			o.scope = parseScope(str)
		}
		if str := anyStr(args["fields"]); str != "" {
			o.fields = parseFields(str)
		}
		o.sinceSeq = int64(parseIntDefault(anyStr(args["sinceSeq"]), 0))
		data, infos, warns, trunc, nc := s.buildSnapshot(o)
		return jsonStr(map[string]any{"data": data, "infos": infos, "warnings": warns, "truncated": trunc, "nextCursor": nc}), false
	case "pulse.get_metrics":
		out := map[string]any{}
		for _, sm := range s.store.Latest(nil) {
			if keys, ok := args["keys"].([]any); ok && len(keys) > 0 {
				hit := false
				for _, k := range keys {
					if anyStr(k) == sm.MetricKey {
						hit = true
					}
				}
				if !hit {
					continue
				}
			}
			out[sm.MetricKey] = sm.Value
		}
		return jsonStr(out), false
	case "pulse.get_history":
		key := anyStr(args["key"])
		from := int64(parseIntDefault(anyStr(args["from"]), 0))
		to := int64(parseIntDefault(anyStr(args["to"]), 0))
		step := parseIntDefault(anyStr(args["step"]), 60000)
		if to == 0 {
			to = time.Now().UnixMilli()
		}
		if from == 0 {
			from = to - 3600000
		}
		if key == "" || s.tdb == nil {
			return "{}", false
		}
		pts, _, _ := s.tdb.Query(key, from, to, int64(step), "")
		var sb strings.Builder
		for _, p := range pts {
			fmt.Fprintf(&sb, "%d,%g\n", p.TS, p.Avg)
		}
		return sb.String(), false
	case "pulse.get_processes":
		top := parseIntDefault(anyStr(args["top"]), 10)
		procs := s.store.Processes()
		if len(procs) > top {
			procs = procs[:top]
		}
		return jsonStr(procs), false
	case "pulse.get_alerts":
		if s.engine == nil {
			return `{"enabled":false}`, false
		}
		return jsonStr(map[string]any{"active": s.engine.Active(), "stats": s.engine.Stats()}), false
	case "pulse.get_casts":
		limit := parseIntDefault(anyStr(args["limit"]), 10)
		list := map[string]any{"count": 0}
		if s.casts != nil {
			l := s.casts.List()
			if len(l) > limit {
				l = l[len(l)-limit:]
			}
			list = map[string]any{"count": len(l), "items": l}
		}
		return jsonStr(list), false
	case "pulse.get_capabilities":
		return jsonStr(s.caps.Entries), false
	case "pulse.explain":
		target := anyStr(args["target"])
		return s.explainText(target), false
	default:
		return "unknown tool " + name, true
	}
}

func anyStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// explainText：L.3 语义摘要——人话结论 + 关键数值 + 原因；无 metric 命中时给概览。
func (s *Server) explainText(target string) string {
	// derefF：Sample.Value 为 *float64（可能为 nil）→ 安全取值
	derefF := func(p *float64) float64 {
		if p != nil {
			return *p
		}
		return 0
	}
	if target == "" {
		procs := s.store.Processes()
		act := 0
		if s.engine != nil {
			act = len(s.engine.Active())
		}
		return fmt.Sprintf("概览：node=%s platform=%s seq=%d；Top 进程 %s（%.1f%%）；活动告警 %d 条；诊断细节走 pulse.get_snapshot{scope:\"diagnostics\"}",
			s.nodeID, s.caps.Platform, s.store.Seq(),
			func() string {
				if len(procs) > 0 {
					return procs[0].Name
				}
				return "-"
			}(),
			func() float64 {
				if len(procs) > 0 {
					return procs[0].CPUUtilPct
				}
				return 0
			}(), act)
	}
	latest := s.store.Latest([]string{target})
	if len(latest) == 0 {
		// 模糊命中
		var hits []string
		for _, sm := range s.store.Latest(nil) {
			if strings.Contains(sm.MetricKey, target) {
				hits = append(hits, fmt.Sprintf("%s=%g%s", sm.MetricKey, derefF(sm.Value), sm.Unit))
			}
		}
		if len(hits) == 0 {
			return fmt.Sprintf("%s：无最新读数（键不存在或环空）；能力清单查 pulse.get_capabilities", target)
		}
		return fmt.Sprintf("%s 近似命中：%s", target, strings.Join(hits, "；"))
	}
	sm := latest[0]
	est := ""
	if sm.Estimate {
		est = "（估算值 estimate=true）"
	}
	return fmt.Sprintf("%s = %g %s；quality=%s source=%s ts=%d%s。阈值/告警上下文查 pulse.get_alerts",
		sm.MetricKey, derefF(sm.Value), sm.Unit, sm.Quality, sm.Source, sm.TS, est)
}
