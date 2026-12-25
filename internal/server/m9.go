// M9（2026-12-25）：附录 H/I/J 与 G.1 补全的服务端部分。
// - embed 能力探测与降级链（H.6 / I.6）：probe / snapshot / official 三端点 + allowlist 校验（H.5）
// - 控制类操作（G.1 /api/v1/control）：管理员 + 二次确认 token + 审计日志 + WS control_ack 帧
// - 导出补全（2.7 / G.1）：Prometheus 文本格式 + PDF 诊断报告（Base-14 Helvetica，零依赖）
// - 布局 JSON v2 字段归一（I.4 / J.7）：security.embed 与 flair.barTexture 缺省补齐
// - 审计日志（H.5）：<dataDir>/audit.log NDJSON（embed 变更 / 降级 / 控制 / 布局保存）
package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"pulsepro/internal/alerts"
	"pulsepro/internal/model"
)

// --- 审计日志（H.5：embed 变更 / 降级 / 控制 / 布局保存均写本地审计） ---

func (s *Server) audit(kind string, v map[string]any) {
	if v == nil {
		v = map[string]any{}
	}
	v["kind"] = kind
	v["ts"] = time.Now().UnixMilli()
	b, _ := json.Marshal(v)
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	f, err := os.OpenFile(filepath.Join(s.dataDir, "audit.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	f.Write(append(b, '\n'))
}

// --- embed 能力探测（H.6 / I.6） ---

// embedProbeCached 探测结果缓存（60s 内复用，避免每拍打第三方）。
type embedProbeCached struct {
	info model.EmbedInfo
	at   int64
}

// officialEmbedRegistry 官方 embed / widget / API 登记（I.6 /embed/official；方案 G）。
var officialEmbedRegistry = []map[string]any{
	{"provider": "grafana", "name": "Grafana", "embedUrl": "{base}/d-solo/{uid}?panelId={id}&kiosk",
		"note": "allow_embedding=true + cookie_samesite；分享面板走 /render/d-solo"},
	{"provider": "home-assistant", "name": "Home Assistant", "embedUrl": "{base}/hassio-sidebar?external",
		"note": "webpage card：iframe + aspect_ratio + allow；HTTPS 不嵌 HTTP"},
	{"provider": "prometheus", "name": "Prometheus", "embedUrl": "{base}/graph?g0.expr={expr}",
		"note": "官方 graph embed；Grafana 数据源更常走面板分享"},
	{"provider": "proxmox", "name": "Proxmox VE", "embedUrl": "{base}:8006",
		"note": "管理页常拒 iframe → 本地壳 WebView 或快照"},
	{"provider": "kibana", "name": "Kibana", "embedUrl": "{base}/app/dashboards#/{id}",
		"note": "官方 embed 模式需开启"},
}

// embedAllowlist 汇总所有布局的 security.embed.allowlist（H.5：拒绝任意 URL，防开放代理）。
func (s *Server) embedAllowlist() []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(b []byte) {
		var l struct {
			Security struct {
				Embed struct {
					Allowlist []string `json:"allowlist"`
				} `json:"embed"`
			} `json:"security"`
		}
		if json.Unmarshal(b, &l) == nil {
			for _, a := range l.Security.Embed.Allowlist {
				if !seen[a] {
					seen[a] = true
					out = append(out, a)
				}
			}
		}
	}
	dir := filepath.Join(s.dataDir, "layouts")
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil {
				add(b)
			}
		}
	}
	sort.Strings(out)
	return out
}

func originOf(raw string) (scheme, hostport string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", "", false
	}
	return u.Scheme, u.Host, true
}

// handleEmbedProbe：服务端探测目标站嵌入许可（H.6）。
// GET /api/v1/embed/probe?url=<target>[&origin=<pulse 自身 origin>]
func (s *Server) handleEmbedProbe(w http.ResponseWriter, r *http.Request) {
	target := r.URL.Query().Get("url")
	if target == "" {
		writeJSON(w, 400, map[string]any{"status": "error", "error": "url required"})
		return
	}
	origin := r.URL.Query().Get("origin")
	if origin == "" {
		origin = "http://" + r.Host
	}
	s.embedMu.Lock()
	if c, ok := s.embedCache[target]; ok && time.Now().UnixMilli()-c.at < 60_000 {
		s.embedMu.Unlock()
		writeJSON(w, 200, map[string]any{"status": "success", "embed": c.info, "cached": true})
		return
	}
	s.embedMu.Unlock()

	info := s.probeEmbed(target, origin)
	s.embedMu.Lock()
	if s.embedCache == nil {
		s.embedCache = map[string]embedProbeCached{}
	}
	s.embedCache[target] = embedProbeCached{info: info, at: time.Now().UnixMilli()}
	s.embedMu.Unlock()
	// WS embed_status 帧（I.6）：组件状态变化即时推送
	s.hub.Broadcast(map[string]any{"type": "embed_status", "ts": time.Now().UnixMilli(),
		"url": target, "status": info.Status, "suggestedMode": info.SuggestedMode, "reason": info.Note})
	s.audit("embed_probe", map[string]any{"url": target, "status": info.Status, "mode": info.SuggestedMode})
	writeJSON(w, 200, map[string]any{"status": "success", "embed": info, "cached": false})
}

// probeEmbed 单次探测：allowlist → HTTP 头 → H.6 状态机。
func (s *Server) probeEmbed(target, origin string) model.EmbedInfo {
	info := model.EmbedInfo{Status: "unknown", SuggestedMode: "iframe", ProbedAt: time.Now().UnixMilli()}
	_, thost, ok := originOf(target)
	if !ok {
		info.Note = "URL 无法解析"
		return info
	}
	// H.5：allowlist 校验（空表 = 拒绝，防开放代理）
	allow := s.embedAllowlist()
	inList := false
	for _, a := range allow {
		_, ah, _ := originOf(a)
		if ah == thost {
			inList = true
			break
		}
	}
	if !inList {
		info.Status = "blocked"
		info.SuggestedMode = "link"
		info.Note = fmt.Sprintf("allowlist 未命中（%d 条；H.5 防开放代理）", len(allow))
		return info
	}
	// 官方登记（方案 G 优先）
	for _, o := range officialEmbedRegistry {
		if strings.HasPrefix(thost, o["provider"].(string)) || strings.Contains(thost, o["provider"].(string)) {
			info.Status = "official_embed"
			info.SuggestedMode = "widget"
			info.OfficialEmbedURL = fmt.Sprintf(o["embedUrl"].(string), map[string]any{"base": target})
			info.Note = o["note"].(string)
			return info
		}
	}
	// 混合内容（H.4：HTTPS 页面嵌 HTTP，localhost 例外）
	tscheme, _, _ := originOf(target)
	oscheme, _, _ := originOf(origin)
	if oscheme == "https" && tscheme == "http" && !strings.Contains(thost, "localhost") && !strings.HasPrefix(thost, "127.") {
		info.Status = "mixed_content"
		info.SuggestedMode = "snapshot"
		info.Note = "HTTPS 部署嵌 HTTP 目标被拦截（H.4）"
		return info
	}
	// HTTP 探测：X-Frame-Options / CSP frame-ancestors / 登录态
	client := &http.Client{Timeout: 5 * time.Second}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, target, nil)
	resp, err := client.Do(req)
	if err != nil {
		info.Note = "探测超时/失败：" + err.Error()
		return info
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	xfo := resp.Header.Get("X-Frame-Options")
	csp := resp.Header.Get("Content-Security-Policy")
	info.DetectedHeaders = append(info.DetectedHeaders, "X-Frame-Options: "+xfo, "CSP: "+csp)
	_, oh, _ := originOf(origin)
	sameOrigin := oh == thost
	faNone := strings.Contains(csp, "frame-ancestors 'none'") || strings.EqualFold(xfo, "DENY")
	faSelf := strings.Contains(csp, "frame-ancestors 'self'") || strings.EqualFold(xfo, "SAMEORIGIN")
	switch {
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		info.Status = "auth_required"
		info.RequiresAuth = true
		info.SuggestedMode = "webview"
		info.Note = fmt.Sprintf("HTTP %d：需登录态且跨站 Cookie 受限（H.6）", resp.StatusCode)
	case faNone:
		info.Status = "blocked"
		info.SuggestedMode = "snapshot"
		info.Note = "DENY / frame-ancestors 'none'：降级快照卡片 + 打开原页（H.6）"
	case faSelf && !sameOrigin:
		info.Status = "embeddable_sameorigin"
		info.SuggestedMode = "snapshot"
		info.Note = "仅允许同源：经同源代理或快照（H.6）"
	case faSelf && sameOrigin:
		info.Status = "embeddable"
		info.SameSite = true
		info.SuggestedMode = "iframe"
		info.Note = "SAMEORIGIN 且同源：可直接 iframe"
	default:
		info.Status = "embeddable"
		info.SuggestedMode = "iframe"
		info.Note = "无拒绝嵌入头：iframe（方案 A）"
	}
	return info
}

// embedSnapDir 快照输出目录。坑 7：snap chromium 的 /tmp 是私有命名空间，
// dataDir 在 /tmp 下时改落 /root/pulse-embed（真实文件系统，服务端与 chromium 都看得见）。
func (s *Server) embedSnapDir() string {
	if strings.HasPrefix(s.dataDir, "/tmp/") {
		return "/root/pulse-embed"
	}
	return filepath.Join(s.dataDir, "embed")
}

// renderEmbedSnap 渲染/复用快照（30s 新鲜度）。返回 png 路径与如实错误。
func (s *Server) renderEmbedSnap(target string) (string, error) {
	bin := ""
	for _, c := range []string{"chromium", "chromium-browser", "google-chrome", "/snap/bin/chromium"} {
		if p, err := exec.LookPath(c); err == nil {
			bin = p
			break
		}
	}
	if bin == "" {
		return "", fmt.Errorf("no chromium/chrome: snapshot render unavailable")
	}
	dir := s.embedSnapDir()
	os.MkdirAll(dir, 0o755)
	h := sha256.Sum256([]byte(target))
	png := filepath.Join(dir, fmt.Sprintf("%x.png", h[:8]))
	stale := true
	if fi, err := os.Stat(png); err == nil {
		stale = time.Since(fi.ModTime()) > 30*time.Second
	}
	if stale {
		cmd := exec.Command(bin, "--headless=new", "--disable-gpu", "--no-sandbox",
			"--window-size=1280,800", "--screenshot="+png, target)
		if out, err := cmd.CombinedOutput(); err != nil {
			return png, fmt.Errorf("%v: %s", err, string(max(out, 300)))
		}
	}
	return png, nil
}

// handleEmbedSnapshot：快照元数据（方案 D；H.3）。chromium 在位才渲染，否则如实 unavailable。
func (s *Server) handleEmbedSnapshot(w http.ResponseWriter, r *http.Request) {
	target := r.URL.Query().Get("url")
	if target == "" {
		writeJSON(w, 400, map[string]any{"status": "error", "error": "url required"})
		return
	}
	png, err := s.renderEmbedSnap(target)
	if err != nil {
		writeJSON(w, 200, map[string]any{"status": "success", "enabled": false, "note": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"status": "success", "enabled": true,
		"url": target, "path": png, "imageUrl": "/api/v1/embed/image?url=" + url.QueryEscape(target),
		"lastUpdated": time.Now().UnixMilli(), "openOriginal": target})
}

// handleEmbedImage 快照图片本体（snapshot_card 的 <img src>；I.3 / H.3 方案 D）。
func (s *Server) handleEmbedImage(w http.ResponseWriter, r *http.Request) {
	target := r.URL.Query().Get("url")
	if target == "" {
		http.Error(w, "url required", 400)
		return
	}
	png, err := s.renderEmbedSnap(target)
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store") // H.5 隐私：快照不缓存
	http.ServeFile(w, r, png)
}

func max(b []byte, n int) []byte {
	if len(b) > n {
		return b[:n]
	}
	return b
}

func minB(b []byte, n int) []byte {
	if len(b) > n {
		return b[:n]
	}
	return b
}

// handleEmbedOfficial：官方 embed / widget / API 登记清单（I.6 /embed/official）。
func (s *Server) handleEmbedOfficial(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"status": "success", "official": officialEmbedRegistry})
}

// --- 控制类操作（G.1 /api/v1/control：管理员 + 二次确认 + 审计） ---

// IssueControlToken 签发 60s 二次确认 token（handleAuth purpose=control 用）。
func (s *Server) IssueControlToken(tok string, exp int64) {
	s.ctrlMu.Lock()
	s.ctrlTokens[tok] = exp
	s.ctrlMu.Unlock()
}

// ConsumeControlToken 二次确认 token 一次性消费。
func (s *Server) ConsumeControlToken(tok string) bool {
	s.ctrlMu.Lock()
	exp, ok := s.ctrlTokens[tok]
	delete(s.ctrlTokens, tok)
	s.ctrlMu.Unlock()
	return ok && exp > time.Now().UnixMilli()
}

// SetIntervalMs 采集间隔（control set_interval 用；0 = 未设置）。
func (s *Server) SetIntervalMs(ms int64) { s.desiredInterval.Store(ms) }

// DesiredIntervalMs 主循环读取（0 = 保持现状）。
func (s *Server) DesiredIntervalMs() int64 { return s.desiredInterval.Load() }

func (s *Server) handleControl(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"status": "error", "error": "method"})
		return
	}
	// 管理员 = 主 token（分享 token 只读，G.1 三级权限）
	if r.URL.Query().Get("token") != s.token && r.Header.Get("X-Pulse-Token") != s.token {
		writeJSON(w, 403, map[string]any{"status": "error", "error": "admin only", "errorType": "auth"})
		return
	}
	var body struct {
		Target       string  `json:"target"`
		Op           string  `json:"op"`
		Value        float64 `json:"value"`
		ConfirmToken string  `json:"confirmToken"`
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	json.Unmarshal(b, &body)
	if body.Target == "" || body.Op == "" {
		writeJSON(w, 400, map[string]any{"status": "error", "error": "target/op required"})
		return
	}
	if !s.ConsumeControlToken(body.ConfirmToken) {
		writeJSON(w, 409, map[string]any{"status": "error",
			"error": "confirmToken 缺失/过期（先 POST /api/v1/auth {\"purpose\":\"control\"}）", "errorType": "confirm"})
		return
	}
	status, note := "recorded", "provider control 待接（G.3 ControlCommand；当前仅 set_interval 实装）"
	if body.Op == "set_interval" {
		if ms := int64(body.Value); ms >= 100 && ms <= 60_000 {
			s.SetIntervalMs(ms)
			status, note = "applied", fmt.Sprintf("采集间隔 -> %dms", ms)
		} else {
			status, note = "rejected", "interval 须 100–60000ms"
		}
	}
	s.hub.Broadcast(map[string]any{"type": "control_ack", "ts": time.Now().UnixMilli(),
		"target": body.Target, "op": body.Op, "value": body.Value, "status": status, "note": note})
	s.audit("control", map[string]any{"target": body.Target, "op": body.Op, "value": body.Value, "status": status})
	writeJSON(w, 200, map[string]any{"status": "success", "target": body.Target, "op": body.Op,
		"value": body.Value, "controlStatus": status, "note": note})
}

// --- 导出补全（2.7 / G.1）：Prometheus 文本 + PDF 诊断报告 ---

// promName metricKey -> Prometheus 指标名（点/横线 -> 下划线）。
func promName(key string) string {
	return "pulse_" + strings.NewReplacer(".", "_", "-", "_", ":", "_").Replace(key)
}

// writePrometheus 历史点按 gauge 样本导出（带时间戳；G.1 format=prometheus）。
func (s *Server) writePrometheus(w http.ResponseWriter, keys []string, from, to, step int64) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	caps := map[string]model.CapabilityEntry{}
	for _, e := range s.caps.Entries {
		caps[e.MetricKey] = e
	}
	fmt.Fprintf(w, "# pulse-pro export node=%s platform=%s\n", s.nodeID, s.caps.Platform)
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		name := promName(k)
		note := ""
		if e, ok := caps[k]; ok && e.Note != "" {
			note = e.Note
		}
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n", name, note, name)
		unit := ""
		if latest := s.store.Latest([]string{k}); len(latest) > 0 {
			unit = latest[0].Unit
		}
		for _, p := range s.store.History(k, from, to, step) {
			fmt.Fprintf(w, "%s{node=%q,platform=%q,unit=%q} %g %d\n",
				name, s.nodeID, s.caps.Platform, unit, p.Avg, p.TS)
		}
	}
}

// pdfText 一行文本（Base-14 Helvetica；转义括号反斜杠）。
func pdfEsc(t string) string {
	t = strings.ReplaceAll(t, "\\", "\\\\")
	t = strings.ReplaceAll(t, "(", "\\(")
	t = strings.ReplaceAll(t, ")", "\\)")
	return t
}

// buildPDF 最小 PDF 1.4（零依赖：Catalog/Pages/Page/Contents/Font + xref）。
// 文案用 ASCII（Base-14 无 CJK；中文内嵌留 M10+，如实标注）。
func buildPDF(lines []string) []byte {
	var sb strings.Builder
	sb.WriteString("%PDF-1.4\n")
	offs := []int{0, 0, 0, 0, 0, 0}
	obj := func(n int, body string) {
		offs[n] = sb.Len()
		fmt.Fprintf(&sb, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	// 内容流：每行一个 BT/Tm/Tj/ET
	var content strings.Builder
	y := 800
	content.WriteString("BT\n")
	for _, ln := range lines {
		sz := 10
		if strings.HasPrefix(ln, "## ") { // 标题行
			sz = 14
			ln = ln[3:]
		}
		fmt.Fprintf(&content, "/F1 %d Tf 1 0 0 1 50 %d Tm (%s) Tj\n", sz, y, pdfEsc(ln))
		y -= sz + 6
		if y < 40 { // 超页：截断（M9 报告单页；多页留 M10+）
			content.WriteString("ET\n")
			break
		}
	}
	content.WriteString("ET\n")
	cb := content.String()
	obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	obj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	obj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>")
	obj(4, fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(cb), cb))
	obj(5, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	xref := sb.Len()
	fmt.Fprintf(&sb, "xref\n0 6\n0000000000 65535 f \n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&sb, "%010d 00000 n \n", offs[i])
	}
	fmt.Fprintf(&sb, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)
	return []byte(sb.String())
}

// writePDFReport 一键诊断报告（2.7）：关键快照 + 人话结论（ASCII）。
func (s *Server) writePDFReport(w http.ResponseWriter, keys []string) {
	now := time.Now()
	latest := s.store.Latest(keys)
	procs := s.store.Processes()
	if len(procs) > 8 {
		procs = procs[:8]
	}
	lines := []string{
		"## Pulse Pro Diagnostic Report",
		fmt.Sprintf("Generated: %s  Node: %s  Platform: %s", now.Format("2006-01-02 15:04:05"), s.nodeID, s.caps.Platform),
		fmt.Sprintf("Kernel/Build: %s  Seq: %d", s.caps.KernelOrBuild, s.store.Seq()),
		"",
		"## Key Metrics",
	}
	if len(latest) == 0 {
		lines = append(lines, "(no samples yet)")
	}
	for _, sm := range latest {
		v := "unavailable"
		if sm.Value != nil {
			v = strconv.FormatFloat(*sm.Value, 'g', 4, 64)
		}
		est := ""
		if sm.Estimate {
			est = " [estimate]"
		}
		lines = append(lines, fmt.Sprintf("%-34s %10s %-8s %s%s", sm.MetricKey, v, sm.Unit, sm.Quality, est))
	}
	lines = append(lines, "", "## Top Processes (by CPU)")
	for _, p := range procs {
		lines = append(lines, fmt.Sprintf("pid %-7d %-24s cpu %.1f%%  rss %dMB",
			p.PID, p.Name, p.CPUUtilPct, p.MemRSSBytes>>20))
	}
	lines = append(lines, "", "## Alerts")
	if s.engine != nil {
		act := s.engine.Active()
		if len(act) == 0 {
			lines = append(lines, "no active alerts")
		}
		for _, a := range act {
			lines = append(lines, fmt.Sprintf("[%s] %s = %g (thr %g, %ds) %s",
				a.Level, a.MetricKey, a.Value, a.Threshold, a.DurationS, a.Message))
		}
	} else {
		lines = append(lines, "alerts engine off")
	}
	lines = append(lines, "", "## Conclusions (plain language)")
	lines = append(lines, pdfConclusions(latest, procs, s.engine)...)
	lines = append(lines, "", "Note: report text is ASCII (Base-14 Helvetica, zero deps); CJK font embedding planned M10+.")
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", "attachment; filename=pulse-report.pdf")
	w.Write(buildPDF(lines))
}

// pdfConclusions 人话结论（2.7）：阈值 + 趋势的朴素判断，不冒充智能。
func pdfConclusions(latest []model.Sample, procs []model.ProcessInfo, eng *alertsEngine) []string {
	var out []string
	hot, cold := 0, 0
	for _, sm := range latest {
		if sm.Value == nil {
			continue
		}
		v := *sm.Value
		if strings.Contains(sm.MetricKey, "temp") && v > 80 {
			hot++
		}
		if strings.HasSuffix(sm.MetricKey, ".util") && sm.MetricKey != "cpu.total.util" && v > 90 {
			cold++
		}
	}
	if hot > 0 {
		out = append(out, fmt.Sprintf("- %d sensor(s) above 80C: cooling headroom worth watching.", hot))
	}
	for _, sm := range latest {
		if sm.MetricKey == "cpu.total.util" && sm.Value != nil && *sm.Value > 85 {
			out = append(out, fmt.Sprintf("- CPU util %.1f%%: high load, expect fan noise.", *sm.Value))
		}
		if sm.MetricKey == "memory.used.percent" && sm.Value != nil && *sm.Value > 90 {
			out = append(out, fmt.Sprintf("- Memory %.1f%%: nearing capacity.", *sm.Value))
		}
	}
	if len(procs) > 0 && procs[0].CPUUtilPct > 50 {
		out = append(out, fmt.Sprintf("- Top process %s (pid %d) uses %.1f%% CPU.", procs[0].Name, procs[0].PID, procs[0].CPUUtilPct))
	}
	if eng != nil {
		if n := len(eng.Active()); n > 0 {
			out = append(out, fmt.Sprintf("- %d active alert(s): see alert bar.", n))
		}
	}
	if len(out) == 0 {
		out = append(out, "- Nothing alarming: metrics within normal ranges.")
	}
	return out
}

// alertsEngine 别名（pdfConclusions 参数用）。
type alertsEngine = alerts.Engine

// --- 布局 JSON v2 归一（I.4 / J.7：缺省补齐，旧布局导入不炸） ---

var layoutEmbedDefaults = map[string]any{
	"allowlist":      []any{},
	"allowHttp":      false,
	"proxyMode":      "off",
	"defaultSandbox": []any{"allow-scripts", "allow-forms"},
	"defaultAllow":   "fullscreen",
	"maxPanels":      8,
}

var barTextureDefaults = map[string]any{
	"preset": "off", "renderer": "auto", "intensity": 0.6, "speed": 1.0,
	"noiseScale": []float64{2.0, 4.0, 8.0}, "noiseWeights": []float64{0.5, 0.3, 0.2},
	"colorRamp": []string{"#FF2200", "#FF8800", "#FFEE00"},
	"capGlow":   true, "clipInset": 0, "topMark": true, "edgeContrast": 4.5,
	"maxFps": 30, "maxEmbers": 24, "respectReducedMotion": true, "bindToValue": false,
}

var embedTypes = map[string]bool{
	"web_panel": true, "webview_panel": true, "snapshot_card": true,
	"link_card": true, "embed_widget": true,
}

// normalizeLayout I.4/J.7：security.embed 与 flair（含 barTexture）缺省补齐；嵌入组件补 embed 对象。
func normalizeLayout(body []byte) []byte {
	var l map[string]any
	if json.Unmarshal(body, &l) != nil {
		return body
	}
	changed := false
	sec, _ := l["security"].(map[string]any)
	if sec == nil {
		sec = map[string]any{}
		l["security"] = sec
		changed = true
	}
	if _, ok := sec["embed"]; !ok {
		sec["embed"] = layoutEmbedDefaults
		changed = true
	}
	flair, _ := l["flair"].(map[string]any)
	if flair == nil {
		flair = map[string]any{"level": "off"}
		l["flair"] = flair
		changed = true
	}
	if _, ok := flair["barTexture"]; !ok {
		flair["barTexture"] = barTextureDefaults
		changed = true
	}
	if comps, ok := l["components"].([]any); ok {
		for _, c := range comps {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := cm["type"].(string)
			if embedTypes[typ] {
				if _, ok := cm["embed"]; !ok {
					cm["embed"] = map[string]any{
						"mode": typToMode(typ), "url": "", "status": "unknown",
						"source": typToSource(typ), "refreshMs": 0, "pauseWhenHidden": true,
					}
					changed = true
				}
			}
		}
	}
	if !changed {
		return body
	}
	out, err := json.Marshal(l)
	if err != nil {
		return body
	}
	return out
}

func typToMode(t string) string {
	switch t {
	case "webview_panel":
		return "webview"
	case "snapshot_card":
		return "snapshot"
	case "link_card":
		return "link"
	case "embed_widget":
		return "widget"
	default:
		return "iframe"
	}
}

func typToSource(t string) string {
	switch t {
	case "webview_panel":
		return "webview"
	case "snapshot_card":
		return "snapshot"
	case "embed_widget":
		return "official_widget"
	case "link_card":
		return "link"
	default:
		return "iframe"
	}
}
