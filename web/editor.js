// Pulse Pro M4 · 拖拽面板编辑器（SRS 4.10/4.11、B.5 工具轨、B.6 锁定字段、G.4 布局 JSON）
// 画布：12 列吸附网格（spanAllowed 3/4/6/8/12）；组件库 9 类（B.6）；
// 右属性面板（指标/颜色/单位/时间范围/阈值）；底部 保存/导入/导出/切换布局（G.1 /api/v1/layouts）。
(() => {
  "use strict";
  const PP = window.PP;
  const $ = (s) => document.querySelector(s);
  const cssv = PP.cssv;
  const TR = { "5min": 300000, "1h": 3600000, "6h": 21600000, "24h": 86400000, "7d": 604800000 };
  const GUTTER = 16, ROW_H = 128;

  // B.6 组件库九类 + I.3 新增五类（M9 = 14 类）
  const TYPES = [
    ["value_card", "数值卡"], ["line", "折线图"], ["stacked_area", "堆叠面积图"],
    ["gauge", "仪表盘（条式，B.5 禁盘面）"], ["heatmap", "热力图"], ["topology", "拓扑图"],
    ["log_stream", "日志流"], ["process_table", "进程表"], ["sparkline", "迷你曲线"],
    ["web_panel", "网页嵌入（iframe）"], ["webview_panel", "本地壳 WebView"],
    ["snapshot_card", "快照卡片"], ["link_card", "链接卡片"], ["embed_widget", "官方 embed"],
    ["stream_panel", "cast 流（K.6）"], ["progress_panel", "cast 进度（K.5）"],
    ["agent_audit_panel", "审计日志（M14）"],
  ];
  const DEF_SPAN = {
    value_card: 3, line: 8, stacked_area: 12, gauge: 4, heatmap: 6,
    topology: 4, log_stream: 4, process_table: 12, sparkline: 3,
    web_panel: 6, webview_panel: 6, snapshot_card: 4, link_card: 3, embed_widget: 4,
    stream_panel: 6, progress_panel: 4,
    agent_audit_panel: 6,
  };
  const DEFAULT_KEY = {
    value_card: "cpu.total.util", line: "cpu.total.util", stacked_area: "power.process.estimate",
    gauge: "cooling.fan1.rpm", heatmap: "memory.used.percent", topology: "system.load1",
    log_stream: "system.alert.count", process_table: "process.all", sparkline: "cpu.total.util",
  };
  // I.3 嵌入五类（无 metricKey，走 embed 配置）
  const EMBED_TYPES = ["web_panel", "webview_panel", "snapshot_card", "link_card", "embed_widget"];
  // M12 cast 两类（K.5/K.6：数据源 = WS cast 帧入的 PP.state.casts；castId 空 = 自动选最新活跃）
  const CAST_TYPES = ["stream_panel", "progress_panel"];
  const EMBED_MODE = { web_panel: "iframe", webview_panel: "webview", snapshot_card: "snapshot", link_card: "link", embed_widget: "widget" };
  // H.6 embedStatus → 图标/文字/色（状态色语义全局唯一且配图标/文字）
  const EMBED_STATUS = {
    embeddable: { ico: "✓", label: "可嵌", cls: "ok" },
    embeddable_sameorigin: { ico: "◐", label: "仅同源", cls: "warn" },
    needs_optin: { ico: "⚠", label: "需开启", cls: "warn" },
    blocked: { ico: "✕", label: "拒嵌", cls: "danger" },
    official_embed: { ico: "★", label: "官方嵌入", cls: "ok" },
    mixed_content: { ico: "⚠", label: "混合内容", cls: "warn" },
    auth_required: { ico: "🔒", label: "需登录", cls: "warn" },
    unknown: { ico: "?", label: "未知", cls: "" },
  };
  // Flame Bar（附录 J）：组件级 barTexture 经 PP.barCfg 解析（FX 档位门控 + 布局/全局覆盖）
  const flameCfg = (c) => (PP.barCfg ? PP.barCfg(c) : null);
  const embedDom = (u) => { try { return new URL(u).host; } catch { return ""; } };
  const escT = (s) => String(s == null ? "" : s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  // cast 选择：c.castId 指定 → 该会话；否则最近 running；否则最后一个
  const castSel = (c) => {
    const all = Array.from(PP.state.casts.values());
    if (c.castId) return all.find((x) => x.id === c.castId) || null;
    return all.filter((x) => x.meta && x.meta.state === "running").pop() || all[all.length - 1] || null;
  };

  const ed = {
    layout: null, names: [], activeName: "", sel: null, booted: false,
    timer: 0, procs: [], logLines: [], audit: null, auditTs: 0,
  };
  const q = new URLSearchParams(location.search); // ?edit=1 进编辑器；?layout=<name> 指定布局（截图/验收用）

  // ── 数据小工具（只读 PP.state） ──
  const last = (k) => { const b = PP.state.buffers[k]; return b && b.length ? b[b.length - 1].v : null; };
  const win = (k, ms) => {
    const b = PP.state.buffers[k] || []; const cut = Date.now() - ms;
    return b.filter((p) => p.ts >= cut);
  };
  const capSup = (k) => { const e = PP.state.caps.get(k); return !!e && e.support === "supported"; };
  const colorOf = (c) => cssv(c.color || "--data-1", "#33BBEE");
  const stOf = (v, th) => v == null || !th ? "ok" : v >= th.danger ? "danger" : v >= th.warn ? "warn" : "ok";
  const stColor = (s) => cssv(s === "danger" ? "--status-danger" : s === "warn" ? "--status-warn" : "--status-ok", "#52C41A");

  function firstSupportedKey() {
    for (const e of PP.state.caps.values()) if (e.support === "supported") return e.metricKey;
    return "cpu.total.util";
  }

  // ── 渲染：组件体（paintAll 每秒重绘数据区，不动结构/不抢焦点） ──
  function paintBody(el, c) {
    const ms = TR[c.timeRange] || 300000;
    const key = c.metric.key;
    if (c.type === "value_card") {
      const v = last(key), na = !capSup(key) && v == null;
      el.className = "ed-cbody ed-vc" + (na ? " na" : "");
      el.style.borderColor = na ? "" : stColor(stOf(v, c.threshold));
      el.innerHTML = `<span class="num">${na ? "—" : v == null ? "—" : fmtVal(v, c.metric.unit)}</span>` +
        `<span class="unit">${c.metric.unit || ""} · ${c.metric.aggregate || "last"}${na ? " · 不可用" : ""}</span>`;
      return;
    }
    if (c.type === "gauge") {
      const v = last(key), mx = Math.max(c.threshold?.danger || 0, v || 0, 1) * 1.2;
      const s = stColor(stOf(v, c.threshold));
      const fc = flameCfg(c);
      const pct = v == null ? 0 : Math.min(100, v / mx * 100);
      el.className = "ed-cbody ed-gauge";
      el.innerHTML = `<span class="num" style="font-size:22px;font-weight:800">${v == null ? "—" : fmtVal(v, c.metric.unit)} ${c.metric.unit || ""}</span>
        <span class="track"><span class="fill${fc ? " bt-fill bt-" + fc.preset : ""}" style="width:${pct}%;background:${fc ? "" : s}${fc ? `;--bt-i:${fc.intensity};--bt-speed:${fc.speed}` : ""}">${fc && fc.capGlow ? `<span class="bt-cap" style="--bt-i:${fc.intensity}"></span>` : ""}</span></span>
        ${fc && fc.bindToValue ? `<span class="unit" style="font-size:9px;color:var(--text-secondary)">强度随数值</span>` : ""}
        <span class="unit" style="font-size:10px;color:var(--text-secondary)">${v == null ? "不可用" : "满标 " + fmtVal(mx, c.metric.unit)}</span>`;
      return;
    }
    if (c.type === "log_stream") {
      ed.logLines.push({ ts: Date.now(), s: stOf(last(key), c.threshold), t: `${new Date().toLocaleTimeString("zh-CN", { hour12: false })} ${key}=${last(key) == null ? "—" : fmtVal(last(key), c.metric.unit)} ${c.threshold?.line ? "" : ""}` });
      if (ed.logLines.length > 40) ed.logLines.splice(0, ed.logLines.length - 40);
      el.className = "ed-cbody ed-log";
      el.innerHTML = ed.logLines.map((l) => `<span class="${l.s}">${l.t}</span>`).join("");
      el.scrollTop = el.scrollHeight;
      return;
    }
    if (c.type === "stream_panel") {
      const cc = castSel(c);
      el.className = "ed-cbody ed-log";
      if (!cc) {
        el.innerHTML = `<span class="empty">无 cast 会话（pulse-run / pulse-tee 上报后出现）</span>`;
        return;
      }
      const lines = cc.lines.slice(-40);
      el.innerHTML =
        (cc.gap ? `<span class="warn">gap ${cc.gap.from}-${cc.gap.to}（${escT(cc.gap.reason)}）</span>` : "") +
        (cc.meta && cc.meta.cmd ? `<span class="unit">$ ${escT(cc.meta.cmd)}</span>` : "") +
        lines.map((l) => `<span class="${l.ch === "e" ? "warn" : ""}">${l.ts ? new Date(l.ts).toLocaleTimeString("zh-CN", { hour12: false }) : ""} ${l.ch === "e" ? "E " : ""}${escT(l.text)}</span>`).join("");
      el.scrollTop = el.scrollHeight;
      return;
    }
    if (c.type === "progress_panel") {
      const cc = castSel(c);
      el.className = "ed-cbody ed-gauge";
      const p = cc && cc.progress;
      if (!p) {
        el.innerHTML = `<span class="unit">${cc ? "等 cast_progress 帧（K.5 进度推断）" : "无 cast 会话"}</span>`;
        return;
      }
      const pct = p.pct != null ? Math.max(0, Math.min(100, p.pct))
        : (p.current != null && p.total ? Math.min(100, p.current / p.total * 100) : 0);
      const fc = flameCfg(c); // J.7：Flame Bar 联动（barTexture 预设 + bindToValue 强度随进度）
      const qi = fc && fc.bindToValue ? (fc.intensity * (0.3 + 0.7 * pct / 100)).toFixed(2) : (fc ? fc.intensity : 0);
      const qIco = p.quality === "verified" ? "✓" : p.quality === "heartbeat" ? "◉" : "◌";
      el.innerHTML =
        `<span class="num" style="font-size:20px;font-weight:800">${pct.toFixed(1)}%</span>
        <span class="track"><span class="fill${fc ? " bt-fill bt-" + fc.preset : ""}" style="width:${pct}%;${fc ? `--bt-i:${qi};--bt-speed:${fc.speed}` : `background:${cssv("--data-1", "#33BBEE")}`}">${fc && fc.capGlow ? `<span class="bt-cap" style="--bt-i:${qi}"></span>` : ""}</span></span>
        <span class="unit" style="font-size:10px;color:var(--text-secondary)">${qIco} ${escT(p.quality || "?")} · ${escT(p.kind || "?")}${p.stalled ? " · stalled" : ""}${p.elapsed ? " · " + escT(p.elapsed) : ""}${p.remaining ? " 余 " + escT(p.remaining) : ""}${p.note ? " · " + escT(p.note) : ""}${p.lastLine ? " · 末行 " + escT(p.lastLine.slice(0, 40)) : ""}</span>`;
      return;
    }
    // M14：审计日志面板（GET /api/v1/audit 尾；5s 节流缓存，paintAll 每秒只重绘）
    if (c.type === "agent_audit_panel") {
      el.className = "ed-cbody ed-log";
      const now = Date.now();
      if (!ed.audit || now - ed.auditTs > 5000) {
        ed.auditTs = now;
        fetch(tokenUrl("/api/v1/audit?limit=" + (c.auditLimit || 30)))
          .then((r) => r.json())
          .then((j) => { ed.audit = j.entries || []; })
          .catch(() => { });
      }
      const es = ed.audit || [];
      if (!es.length) {
        el.innerHTML = `<span class="empty">audit.log 暂无条目（embed / control / layout_save / agent_snapshot 触发写入）</span>`;
        return;
      }
      el.innerHTML = es.slice(-30).map((e) => {
        const t = e.ts ? new Date(e.ts).toLocaleTimeString("zh-CN", { hour12: false }) : "";
        const det = Object.entries(e).filter(([k]) => k !== "kind" && k !== "ts")
          .map(([k, v]) => `${k}=${typeof v === "object" ? JSON.stringify(v) : v}`).join(" ");
        const cls = e.kind === "agent_snapshot" ? "" : e.kind === "control" ? "warn" : "unit";
        return `<span class="${cls}">${t} ${escT(e.kind || "")} ${escT(det)}</span>`;
      }).join("");
      el.scrollTop = el.scrollHeight;
      return;
    }
    if (c.type === "process_table") {
      const rows = ed.procs.slice(0, 12).map((p) =>
        `<tr><td class="num-col" style="text-align:left">${p.pid}</td><td>${p.name}</td><td class="num-col">${p.cpuPercent.toFixed(1)}</td><td class="num-col">${PP.fmtBytes(p.memRssBytes)}</td></tr>`).join("");
      const fc = flameCfg(c);
      el.className = "ed-cbody";
      el.innerHTML = `<table class="proc-table"><thead><tr><th>PID</th><th>名称</th><th class="num-col">CPU%</th><th class="num-col">RSS</th></tr></thead><tbody>${rows || `<tr><td colspan="4" class="empty">无进程数据</td></tr>`}</tbody></table>` +
        (fc ? `<span class="bt-note">条内纹理 ${fc.preset}${fc.bindToValue ? " · 强度随数值" : ""}（J.7）</span>` : "");
      return;
    }
    if (c.type === "topology") {
      el.className = "ed-cbody";
      // FX-13（F.3）：拓扑流光 + 节点脉冲。签名不变（子域命中集 + FX 档位）则不重建
      // svg——SMIL 动画不重头播放；仅就地更新节点颜色。
      const sig = TOPO_SUBS.map(([n, re]) => n + (topoHit(c, re) ? 1 : 0)).join("")
        + "|" + PP.fxOn("FX-13");
      if (el.dataset.topoSig !== sig) {
        el.innerHTML = topoSvg(c);
        el.dataset.topoSig = sig;
      } else {
        const nodes = el.querySelectorAll(".topo-node");
        TOPO_SUBS.forEach(([name, re], i) => {
          const hit = topoHit(c, re);
          const v = hit ? last(hit.metricKey) : null;
          if (nodes[i]) nodes[i].setAttribute("fill", topoCol(name, hit, v));
          // N12：悬停实时数值——<title> 随 paintBody 逐拍更新
          const tt = nodes[i] && nodes[i].querySelector("title");
          if (tt) tt.textContent = `${name} · ${hit ? (v == null ? "—" : v.toFixed(1)) : "✕ 无 supported 键"}${hit ? " " + hit.metricKey : ""}`;
        });
        const center = el.querySelector(".topo-center");
        if (center) center.setAttribute("fill", colorOf(c));
      }
      return;
    }
    // I.3 嵌入五类（Web 版：webview 自动降级 snapshot，I.8）
    if (EMBED_TYPES.includes(c.type)) {
      const e = c.embed || {};
      let mode = e.mode || EMBED_MODE[c.type] || "iframe";
      if (mode === "webview") mode = "snapshot"; // Web 版无壳 → 快照降级（I.8）
      const st = e.status || "unknown";
      const sm = EMBED_STATUS[st] || EMBED_STATUS.unknown;
      const dom = embedDom(e.url);
      el.className = "ed-cbody ed-embed";
      const head = `<div class="embed-head"><span class="embed-dom" title="来源域名">${dom || "—"}</span>
        <span class="embed-st ${sm.cls}" title="${esc(e.note || st)}">${sm.ico} ${sm.label}</span>
        <button class="btn btn-xs ed-embed-reload" title="独立重载（I.3）">⟳</button>
        <a class="btn btn-xs" href="${esc(e.url || "#")}" target="_blank" rel="noopener" title="打开原页">↗</a></div>`;
      if (mode === "iframe" || mode === "widget") {
        el.innerHTML = head + `<iframe class="embed-frame" loading="lazy" sandbox="${esc((e.sandbox || ["allow-scripts", "allow-forms"]).join(" "))}" allow="${esc(e.allow || "fullscreen")}" referrerpolicy="no-referrer" src="${esc(e.url || "about:blank")}"></iframe>`;
      } else if (mode === "snapshot") {
        el.innerHTML = head + `<div class="embed-snap"><img loading="lazy" alt="快照" src="/api/v1/embed/image?token=${encodeURIComponent(PP.getToken())}&url=${encodeURIComponent(e.url || "")}">
          <span class="embed-snap-note">快照 · ${e.renderIntervalMs ? (e.renderIntervalMs / 1000) + "s 刷新" : "按需"} · <a href="${esc(e.url || "#")}" target="_blank" rel="noopener">打开原页</a></span></div>`;
      } else {
        el.innerHTML = head + `<a class="embed-link" href="${esc(e.url || "#")}" target="_blank" rel="noopener">
          <span class="embed-link-ico">🔗</span><span><b>${esc(c.title || dom || "链接")}</b><br><span class="embed-link-desc">${esc(e.description || dom || "")}</span></span></a>`;
      }
      const rb = el.querySelector(".ed-embed-reload");
      if (rb) rb.addEventListener("click", () => {
        const fr = el.querySelector("iframe");
        if (fr) fr.src = fr.src; // 独立重载，不拖垮其它组件（I.3）
        else { const im = el.querySelector("img"); if (im) im.src = im.src; }
      });
      return;
    }
    // 图类：line / stacked_area / heatmap / sparkline → canvas
    el.className = "ed-cbody";
    el.innerHTML = `<canvas style="width:100%;height:100%;min-height:56px"></canvas>`;
    const cv = el.firstChild;
    if (c.type === "heatmap") drawHeatmap(cv, c, ms);
    else if (c.type === "stacked_area") drawStacked(cv, c, ms);
    else drawLine(cv, c, ms, c.type === "sparkline");
  }

  const fmtVal = (v, unit) => {
    if (unit === "GB" || unit === "bytes") return PP.fmtBytes(v);
    if (unit === "%") return v.toFixed(1);
    return Math.abs(v) >= 100 ? v.toFixed(0) : v.toFixed(1);
  };

  function axes(ctx, W, H, lo, hi, pts, unit) {
    ctx.strokeStyle = cssv("--border-subtle", "#242C3D"); ctx.lineWidth = 1;
    ctx.font = "10px ui-monospace, Menlo, Consolas, monospace";
    for (let i = 0; i <= 2; i++) {
      const y = 6 + (H - 22) * i / 2;
      ctx.beginPath(); ctx.moveTo(30, y); ctx.lineTo(W - 4, y); ctx.stroke();
      ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
      const val = hi - (hi - lo) * i / 2;
      ctx.fillText(val.toFixed(val >= 100 ? 0 : 1), 2, y + 3);
    }
    ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
    ctx.fillText(unit || "", 30, H - 6);
    if (!pts.length) {
      ctx.fillStyle = cssv("--text-disabled", "#525B6E");
      ctx.fillText("暂无数据（等待推送）", 36, H / 2);
    }
  }
  const spanOf = (pts) => {
    let t0 = Infinity, t1 = -Infinity;
    for (const p of pts) { if (p.ts < t0) t0 = p.ts; if (p.ts > t1) t1 = p.ts; }
    return { t0, t1, span: Math.max(t1 - t0, 1) };
  };

  function drawLine(cv, c, ms, mini) {
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const W = cv.clientWidth || 300, H = cv.clientHeight || 120;
    cv.width = W * dpr; cv.height = H * dpr;
    const ctx = cv.getContext("2d"); ctx.scale(dpr, dpr); ctx.clearRect(0, 0, W, H);
    const pts = win(c.metric.key, ms);
    let lo = 0, hi = 100;
    if (pts.length) {
      lo = Math.min(...pts.map((p) => p.v)); hi = Math.max(...pts.map((p) => p.v));
      if (hi - lo < 1e-6) hi = lo + 1;
      const pad = (hi - lo) * 0.15; lo -= pad; hi += pad;
    }
    axes(ctx, W, H, lo, hi, pts, c.metric.unit);
    const th = c.threshold;
    const drawTh = (tv, col) => {
      if (tv == null || !th?.line || tv < lo || tv > hi) return;
      const y = 6 + (H - 22) * (hi - tv) / (hi - lo);
      ctx.save(); ctx.setLineDash([4, 4]); ctx.strokeStyle = col;
      ctx.beginPath(); ctx.moveTo(30, y); ctx.lineTo(W - 4, y); ctx.stroke(); ctx.restore();
    };
    drawTh(th?.warn, cssv("--status-warn", "#FAAD14"));
    drawTh(th?.danger, cssv("--status-danger", "#F5222D"));
    if (pts.length > 1) {
      const { t0, span } = spanOf(pts);
      ctx.strokeStyle = colorOf(c); ctx.lineWidth = 2; ctx.beginPath();
      pts.forEach((p, i) => {
        const x = 30 + (W - 34) * (p.ts - t0) / span;
        const y = 6 + (H - 22) * (hi - p.v) / (hi - lo);
        i === 0 ? ctx.moveTo(x, y) : ctx.lineTo(x, y);
      });
      ctx.stroke();
    }
  }

  // 归因历史缓存（3s）：编辑器 stacked 组件接 /api/v1/process-history 真实历史
  const stackCache = { key: "", ts: 0, series: [] };
  function fetchStack(key, ms) {
    if (stackCache.key === key && Date.now() - stackCache.ts < 3000) return stackCache.series;
    const now = Date.now();
    PP.api("/api/v1/process-history?key=" + encodeURIComponent(key) + "&from=" + (now - ms)
      + "&to=" + now + "&step=2000&limit=5")
      .then((r) => { stackCache.key = key; stackCache.ts = Date.now(); stackCache.series = r.series || []; })
      .catch(() => {});
    return stackCache.series;
  }

  function drawStacked(cv, c, ms) {
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const W = cv.clientWidth || 300, H = cv.clientHeight || 120;
    cv.width = W * dpr; cv.height = H * dpr;
    const ctx = cv.getContext("2d"); ctx.scale(dpr, dpr); ctx.clearRect(0, 0, W, H);
    const cols = ["--data-1", "--data-2", "--data-3", "--data-5", "--data-error"];
    // 归因堆叠：processAttribution 走 /api/v1/process-history 真实历史（§6.11 编辑器侧）
    if (c.metric.processAttribution) {
      const key = /^(process\.|power\.process\.|gpu\.0\.vram\.process)/.test(c.metric.key)
        ? c.metric.key : "process.cpu.util";
      const series = fetchStack(key, ms);
      if (!series.length) {
        ctx.fillStyle = cssv("--text-disabled", "#525B6E");
        ctx.font = "10px ui-monospace, monospace";
        ctx.fillText("归因历史加载中…（/api/v1/process-history）", 34, H / 2);
        return;
      }
      // 真实历史堆叠：按时间桶跨系列累加（与总览页同口径）
      const buckets = new Map();
      for (let i = 0; i < series.length; i++) {
        for (const p of series[i].points) {
          let b = buckets.get(p.ts);
          if (!b) { b = new Array(series.length).fill(0); buckets.set(p.ts, b); }
          b[i] = p.avg;
        }
      }
      const tsArr = Array.from(buckets.keys()).sort((a, b) => a - b);
      let max = 0;
      for (const t of tsArr) { let s = 0; for (const v of buckets.get(t)) s += v; if (s > max) max = s; }
      if (max <= 0) max = 1;
      const t0 = tsArr[0], span = Math.max(tsArr[tsArr.length - 1] - t0, 1);
      const X = (t) => 30 + (W - 34) * (t - t0) / span;
      const Y = (v) => 6 + (H - 22) * (1 - v / max);
      for (let i = 0; i < series.length; i++) {
        const top = [], bot = [];
        for (const t of tsArr) {
          let base = 0;
          for (let k = 0; k < i; k++) base += buckets.get(t)[k];
          bot.push([X(t), Y(base)]);
          top.push([X(t), Y(base + buckets.get(t)[i])]);
        }
        ctx.fillStyle = cssv(cols[i % cols.length], "#33BBEE");
        ctx.globalAlpha = 0.85;
        ctx.beginPath();
        top.forEach((p, k) => (k ? ctx.lineTo(p[0], p[1]) : ctx.moveTo(p[0], p[1])));
        for (let k = bot.length - 1; k >= 0; k--) ctx.lineTo(bot[k][0], bot[k][1]);
        ctx.closePath(); ctx.fill();
        ctx.globalAlpha = 1;
      }
      ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
      ctx.font = "9px ui-monospace, monospace";
      ctx.fillText(series.map((s) => s.name || s.pid).join(" · ") + " · 真实历史", 30, H - 2);
      return;
    }
    const bands = (c.metric.stackKeys || [c.metric.key]).map((k) => ({ label: k, v: last(k) || 0 }));
    const total = bands.reduce((a, b) => a + b.v, 0) || 1;
    let y = H - 6;
    bands.forEach((b, i) => {
      const h = Math.max(2, (b.v / total) * (H - 20));
      ctx.fillStyle = cssv(cols[i % cols.length], "#33BBEE");
      ctx.fillRect(30, y - h, W - 34, h);
      ctx.fillStyle = cssv("--bg-card", "#141A28");
      ctx.font = "10px ui-monospace, Menlo, monospace";
      if (h > 12) ctx.fillText(`${b.label} ${b.v.toFixed(1)}`, 34, y - h / 2 + 3);
      y -= h;
    });
    ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
    ctx.fillText(c.metric.unit || "", 30, H - 2);
  }

  // 热力色阶（有序渐变 A→B→C→D 连续；FX-15 过渡在色阶上线性插值，不引入误导中间色）
  const heatMix = (t) => {
    const A = [0, 119, 187], B = [51, 187, 238], C = [250, 173, 20], D = [245, 34, 45];
    const seg = (p, q, u) => p.map((x, i) => Math.round(x + (q[i] - x) * u));
    return t < .5 ? seg(A, B, t * 2) : t < .75 ? seg(B, C, (t - .5) * 4) : seg(C, D, (t - .75) * 4);
  };
  function heatPaint(cv, c, lo, hi, colors) {
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const W = cv.clientWidth || 300, H = cv.clientHeight || 120;
    cv.width = W * dpr; cv.height = H * dpr;
    const ctx = cv.getContext("2d"); ctx.scale(dpr, dpr); ctx.clearRect(0, 0, W, H);
    const N = 48, bw = (W - 30) / N;
    colors.forEach((rgb, i) => {
      if (!rgb) return;
      ctx.fillStyle = `rgb(${rgb[0]},${rgb[1]},${rgb[2]})`;
      ctx.fillRect(30 + i * bw, 6, Math.max(1, bw - 1), H - 22);
    });
    ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
    ctx.font = "10px ui-monospace, Menlo, monospace";
    ctx.fillText(`${c.metric.key} ${lo.toFixed(1)}–${hi.toFixed(1)}${c.metric.unit || ""} · 48 桶`, 30, H - 6);
  }
  function drawHeatmap(cv, c, ms) {
    const pts = win(c.metric.key, ms);
    const N = 48;
    const buckets = new Array(N).fill(null);
    const t0 = Date.now() - ms;
    for (const p of pts) {
      const i = Math.min(N - 1, Math.max(0, Math.floor((p.ts - t0) / ms * N)));
      (buckets[i] || (buckets[i] = [])).push(p.v);
    }
    const avgs = buckets.map((b) => b ? b.reduce((a, x) => a + x, 0) / b.length : null);
    const vals = avgs.filter((x) => x != null);
    const lo = vals.length ? Math.min(...vals) : 0, hi = vals.length ? Math.max(...vals) : 1;
    const target = avgs.map((v) => v == null ? null : heatMix(hi === lo ? 0 : (v - lo) / (hi - lo)));
    const prev = cv._heatColors;
    cv._heatColors = target;
    // FX-15（F.3）：色值变化 300ms 过渡（上一帧色 → 目标色逐桶插值）
    const changed = prev && prev.length === target.length && target.some((tc, i) => {
      const pc = prev[i];
      return tc && pc && (pc[0] !== tc[0] || pc[1] !== tc[1] || pc[2] !== tc[2]);
    });
    if (PP.fxOn("FX-15") && prev && changed) {
      const token = cv._heatAnim = (cv._heatAnim || 0) + 1;
      const t0f = performance.now();
      const frame = (t) => {
        if (cv._heatAnim !== token) return; // 被更新的帧取代
        const u = Math.min(1, (t - t0f) / 300);
        const cur = target.map((tc, i) => {
          const pc = prev[i];
          if (!tc || !pc) return tc || pc;
          return pc.map((x, k) => Math.round(x + (tc[k] - x) * u));
        });
        heatPaint(cv, c, lo, hi, cur);
        if (u < 1) requestAnimationFrame(frame);
      };
      requestAnimationFrame(frame);
      return;
    }
    heatPaint(cv, c, lo, hi, target);
  }

  const TOPO_SUBS = [
    ["cpu", /cpu\./], ["memory", /memory\./], ["disk", /disk\./], ["net", /net\./],
    ["cooling", /cooling\./], ["power", /power\./], ["gpu", /gpu\./], ["system", /system\./],
  ];
  const TOPO_CX = 130, TOPO_CY = 62;
  const topoNodePos = (i) => {
    const a = i / TOPO_SUBS.length * Math.PI * 2 - Math.PI / 2;
    return [TOPO_CX + Math.cos(a) * 88, TOPO_CY + Math.sin(a) * 46];
  };
  const topoHit = (c, re) => Array.from(PP.state.caps.values())
    .find((e) => re.test(e.metricKey) && e.support === "supported");
  const topoCol = (name, hit, v) => hit
    ? (v != null && v > (name === "cpu" ? 85 : 1e18) ? cssv("--status-danger", "#F5222D") : cssv("--status-ok", "#52C41A"))
    : cssv("--text-disabled", "#525B6E");
  function topoSvg(c) {
    const fx13 = PP.fxOn("FX-13");
    let s = `<svg class="ed-topo" viewBox="0 0 260 130" xmlns="http://www.w3.org/2000/svg">`;
    TOPO_SUBS.forEach(([name, re], i) => {
      const [x, y] = topoNodePos(i);
      const hit = topoHit(c, re);
      const v = hit ? last(hit.metricKey) : null;
      const col = topoCol(name, hit, v);
      s += `<line x1="${TOPO_CX}" y1="${TOPO_CY}" x2="${x}" y2="${y}" stroke="${cssv("--border-subtle", "#242C3D")}" stroke-width="1"/>`;
      // FX-13：节点脉冲（2s，全部同 dur/begin → 同步；既有状态色不变）
      const pulse = fx13 ? `<animate attributeName="r" values="7;8.2;7" dur="2s" repeatCount="indefinite"/>` : "";
      // N12：悬停实时数值（<title> 逐拍更新；状态色 + 图标/文字双提示）
      const vTxt = hit ? (v == null ? "—" : v.toFixed(1)) : "✕ 无 supported 键";
      s += `<circle class="topo-node" cx="${x}" cy="${y}" r="7" fill="${col}">${pulse}<title>${name} · ${vTxt}${hit ? " " + (hit.metricKey || "") : ""}</title></circle>`;
      s += `<text x="${x + 10}" y="${y + 3}" font-size="10" fill="${cssv("--text-secondary", "#8A93A6")}" font-family="monospace">${name}${hit ? " ✓" : " ✕"}</text>`;
      // FX-13：连线流光——光点沿中心→子域路径恒速移动（70px/s，dur 随线长）
      if (fx13) {
        const len = Math.hypot(x - TOPO_CX, y - TOPO_CY);
        const dur = Math.max(0.8, len / 70).toFixed(2);
        s += `<circle class="topo-dot" r="2.2" fill="#fff" opacity="0.85"><animateMotion dur="${dur}s" repeatCount="indefinite" path="M ${TOPO_CX} ${TOPO_CY} L ${x.toFixed(1)} ${y.toFixed(1)}"/></circle>`;
      }
    });
      s += `<circle class="topo-center" cx="${TOPO_CX}" cy="${TOPO_CY}" r="12" fill="${colorOf(c)}"/>`;
      s += `<text x="${TOPO_CX}" y="${TOPO_CY + 3.5}" font-size="10" text-anchor="middle" fill="#fff" font-family="monospace">node</text></svg>`;
      return s;
    }

  // ── 画布结构渲染（B.6 position：colStart/row/colSpan/rowSpan → CSS grid 放置） ──
  function renderCanvas() {
    const cv = $("#ed-canvas");
    cv.innerHTML = "";
    for (const c of ed.layout.components) {
      // B.6 repeat：重复阵列（1–4 份，colSpan 连续排布，12 列钳制）
      const rep = Math.max(1, Math.min(4, c.repeat || 1));
      for (let ri = 0; ri < rep; ri++) {
        const colStart = c.position.colStart + ri * c.position.colSpan;
        const el = document.createElement("div");
        el.className = "ed-comp" + (ed.sel === c.id ? " sel" : "");
        el.dataset.id = c.id;
        el.style.gridColumn = `${colStart} / span ${c.position.colSpan}`;
        el.style.gridRow = `${c.position.row} / span ${c.position.rowSpan}`;
        el.innerHTML = `<div class="ed-head"><span class="ed-title">${c.title || c.id}</span>
          <span class="ed-type">${c.type}</span><button class="ed-del-comp" title="删除组件">×</button></div>
          <div class="ed-cbody"></div><div class="ed-rs" title="拖拽改尺寸（吸附 spanAllowed）"></div>`;
        cv.appendChild(el);
        bindComp(el, c);
        paintBody(el.querySelector(".ed-cbody"), c);
      }
    }
    paintProps();
  }

  function paintAll() {
    for (const el of Array.from($("#ed-canvas").children)) {
      const c = ed.layout.components.find((x) => x.id === el.dataset.id);
      if (c) paintBody(el.querySelector(".ed-cbody"), c);
    }
  }

  // ── 拖拽移动 / 拖拽改尺寸（网格吸附） ──
  function bindComp(el, c) {
    el.addEventListener("pointerdown", (ev) => {
      if (ev.target.closest(".ed-del-comp")) return;
      ed.sel = c.id; renderCanvasSel(); paintProps();
    });
    el.querySelector(".ed-del-comp").addEventListener("click", () => {
      ed.layout.components = ed.layout.components.filter((x) => x.id !== c.id);
      if (ed.sel === c.id) ed.sel = null;
      renderCanvas();
    });
    const head = el.querySelector(".ed-head");
    head.addEventListener("pointerdown", (ev) => {
      if (ev.target.closest(".ed-del-comp")) return;
      ev.preventDefault();
      const rect = $("#ed-canvas").getBoundingClientRect();
      const pitchX = (rect.width + GUTTER) / 12, pitchY = ROW_H + GUTTER;
      const sx = ev.clientX, sy = ev.clientY;
      const c0 = c.position.colStart, r0 = c.position.row;
      let cs = c0, rs = r0;
      let rawX = 0, rawY = 0;
      const move = (e) => {
        rawX = e.clientX - sx; rawY = e.clientY - sy;
        cs = Math.min(12 - c.position.colSpan + 1, Math.max(1, c0 + Math.round((e.clientX - sx) / pitchX)));
        rs = Math.max(1, r0 + Math.round((e.clientY - sy) / pitchY));
        el.style.gridColumn = `${cs} / span ${c.position.colSpan}`;
        el.style.gridRow = `${rs} / span ${c.position.rowSpan}`;
      };
      const up = () => {
        window.removeEventListener("pointermove", move);
        window.removeEventListener("pointerup", up);
        c.position.colStart = cs; c.position.row = rs;
        renderCanvas();
        // FX-05（F.3）：spring 落位（transform 位移回弹，不触发布局重排）
        const nel = document.querySelector('#ed-canvas [data-id="' + c.id + '"]');
        if (window.PP) PP.fxSpring(nel, rawX - (cs - c0) * pitchX, rawY - (rs - r0) * pitchY);
      };
      window.addEventListener("pointermove", move);
      window.addEventListener("pointerup", up);
    });
    const rs = el.querySelector(".ed-rs");
    rs.addEventListener("pointerdown", (ev) => {
      ev.preventDefault(); ev.stopPropagation();
      const rect = $("#ed-canvas").getBoundingClientRect();
      const pitchX = (rect.width + GUTTER) / 12, pitchY = ROW_H + GUTTER;
      const sx = ev.clientX, sy = ev.clientY;
      const sp0 = c.position.colSpan, rp0 = c.position.rowSpan;
      let ns = sp0, nr = rp0;
      const allowed = ed.layout.grid?.spanAllowed || [3, 4, 6, 8, 12];
      const snapSpan = (v) => allowed.reduce((a, b) => Math.abs(b - v) < Math.abs(a - v) ? b : a, allowed[0]);
      let rawX = 0, rawY = 0;
      const move = (e) => {
        rawX = e.clientX - sx; rawY = e.clientY - sy;
        ns = Math.max(1, Math.min(13 - c.position.colStart, snapSpan(sp0 + Math.round((e.clientX - sx) / pitchX))));
        nr = Math.max(1, rp0 + Math.round((e.clientY - sy) / pitchY));
        el.style.gridColumn = `${c.position.colStart} / span ${ns}`;
        el.style.gridRow = `${c.position.row} / span ${nr}`;
      };
      const up = () => {
        window.removeEventListener("pointermove", move);
        window.removeEventListener("pointerup", up);
        c.position.colSpan = ns; c.position.rowSpan = nr;
        renderCanvas();
        const nel = document.querySelector('#ed-canvas [data-id="' + c.id + '"]');
        if (window.PP) PP.fxSpring(nel, rawX - (ns - sp0) * pitchX, rawY - (nr - rp0) * pitchY);
      };
      window.addEventListener("pointermove", move);
      window.addEventListener("pointerup", up);
    });
  }
  function renderCanvasSel() {
    for (const el of Array.from($("#ed-canvas").children))
      el.classList.toggle("sel", el.dataset.id === ed.sel);
  }

  // ── 属性面板（4.10：指标/颜色/单位/时间范围/阈值线；M9：I.3 嵌入字段 + J.7 barTexture） ──
  function paintProps() {
    const box = $("#ed-props");
    const c = ed.layout.components.find((x) => x.id === ed.sel);
    box.hidden = !c;
    if (!c) { box.innerHTML = ""; return; }
    const p = c.position;
    const isEmbed = EMBED_TYPES.includes(c.type);
    const e = c.embed || {};
    const barTypes = ["gauge", "value_card", "process_table", "progress_panel"]; // J.7：仅条状类允许 barTexture
    box.innerHTML = `<span class="ed-props-title">属性 · ${c.type}</span>
      <span class="ed-metric">id=${c.id} · col ${p.colStart}+${p.colSpan} · row ${p.row}+${p.rowSpan}</span>
      <label>标题<input data-f="title" value="${esc(c.title)}"></label>` +
      `<label>repeat<select data-f="rep">${[1, 2, 3, 4].map((n) => `<option value="${n}"${n === (c.repeat || 1) ? " selected" : ""}>${n}</option>`).join("")}</select></label>` +
      (isEmbed ? `
      <label>embed.url<input data-f="eurl" value="${esc(e.url || "")}" placeholder="https://…（须命中 allowlist）"></label>
      <label>mode<select data-f="emode">${["iframe", "webview", "snapshot", "link", "widget"].map((m) => `<option${m === (e.mode || EMBED_MODE[c.type]) ? " selected" : ""}>${m}</option>`).join("")}</select></label>
      <label>status<select data-f="estatus">${Object.keys(EMBED_STATUS).map((s) => `<option value="${s}"${s === (e.status || "unknown") ? " selected" : ""}>${s}</option>`).join("")}</select></label>
      <label>sandbox<input data-f="esandbox" value="${esc((e.sandbox || []).join(" "))}" placeholder="allow-scripts allow-forms"></label>
      <label>allow<input data-f="eallow" value="${esc(e.allow || "fullscreen")}"></label>
      <label>refreshMs<input data-f="erefresh" type="number" step="100" value="${e.refreshMs ?? 0}"></label>
      <label>renderIntervalMs<input data-f="erender" type="number" step="1000" value="${e.renderIntervalMs ?? 30000}"></label>
      <label><input data-f="eopen" type="checkbox" ${e.openOriginal !== false ? "checked" : ""}>打开原页</label>
      <label><input data-f="epause" type="checkbox" ${e.pauseWhenHidden !== false ? "checked" : ""}>不可见暂停</label>
      <button class="btn btn-xs" data-f="eprobe">探测嵌入许可（H.6）</button>
      ` : `
      ` + (CAST_TYPES.includes(c.type) ? `<label>castId<input data-f="castId" value="${esc(c.castId || "")}" placeholder="空 = 最新活跃 cast"></label>` : "") + `
      <label>metricKey<input data-f="key" list="ed-keys" value="${esc(c.metric.key)}">
        <datalist id="ed-keys">${Array.from(PP.state.caps.keys()).map((k) => `<option value="${k}">`).join("")}</datalist></label>
      <label>aggregate<select data-f="agg">${["last", "avg", "sum", "max", "min"].map((a) => `<option${a === (c.metric.aggregate || "last") ? " selected" : ""}>${a}</option>`).join("")}</select></label>
      <label>unit<input data-f="unit" value="${esc(c.metric.unit || "")}"></label>
      <label>color<select data-f="color">${["--data-1", "--data-2", "--data-3", "--data-4", "--data-5", "--data-error", "--status-info", "--status-ok", "--status-warn", "--status-danger"].map((k) => `<option value="${k}"${k === c.color ? " selected" : ""}>${k}</option>`).join("")}</select></label>
      <label>timeRange<select data-f="tr">${Object.keys(TR).map((k) => `<option${k === (c.timeRange || "5min") ? " selected" : ""}>${k}</option>`).join("")}</select></label>
      <label>warn<input data-f="warn" type="number" step="any" value="${c.threshold?.warn ?? 0}"></label>
      <label>danger<input data-f="danger" type="number" step="any" value="${c.threshold?.danger ?? 0}"></label>
      <label>阈值线<input data-f="line" type="checkbox" ${c.threshold?.line ? "checked" : ""}></label>
      `) +
      (barTypes.includes(c.type) ? `
      <span class="ed-props-sep">Flame Bar 条内纹理（附录 J）</span>
      <label>preset<select data-f="btpreset">${["off", "flame", "magma", "energy", "embers", "liquid", "arc", "stripes", "heat"].map((p) => `<option value="${p}"${p === (c.barTexture?.preset || "off") ? " selected" : ""}>${p}</option>`).join("")}</select></label>
      <label>intensity<input data-f="btintensity" type="number" step="0.1" min="0" max="1" value="${c.barTexture?.intensity ?? 0.6}"></label>
      <label>speed<input data-f="btspeed" type="number" step="0.1" min="0.2" max="2" value="${c.barTexture?.speed ?? 1}"></label>
      <label><input data-f="btbind" type="checkbox" ${c.barTexture?.bindToValue ? "checked" : ""}>强度随数值（J.5 bindToValue）</label>
      <label><input data-f="btcap" type="checkbox" ${c.barTexture?.capGlow !== false ? "checked" : ""}>端点燃烧帽（FX-26）</label>
      ` : "") +
      `
      <label>refreshMs<input data-f="refresh" type="number" step="100" value="${c.refreshMs ?? 1000}"></label>
      <label>description<input data-f="desc" value="${esc(c.description || "")}"></label>`;
    box.oninput = (ev) => {
      const f = ev.target.dataset.f; if (!f) return;
      const v = ev.target.type === "checkbox" ? ev.target.checked : ev.target.value;
      if (f === "title") { c.title = v; renderCanvas(); return; }
      else if (f === "rep") { c.repeat = +v; renderCanvas(); return; }
      else if (f === "eurl") { c.embed.url = v; paintAll(); }
      else if (f === "emode") { c.embed.mode = v; paintAll(); }
      else if (f === "estatus") { c.embed.status = v; paintAll(); }
      else if (f === "esandbox") { c.embed.sandbox = String(v).split(/\s+/).filter(Boolean); paintAll(); }
      else if (f === "eallow") { c.embed.allow = v; paintAll(); }
      else if (f === "erefresh") { c.embed.refreshMs = +v; }
      else if (f === "erender") { c.embed.renderIntervalMs = +v; paintAll(); }
      else if (f === "eopen") { c.embed.openOriginal = v; }
      else if (f === "epause") { c.embed.pauseWhenHidden = v; }
      else if (f === "btpreset") { c.barTexture = c.barTexture || {}; c.barTexture.preset = v; paintAll(); }
      else if (f === "btintensity") { c.barTexture = c.barTexture || {}; c.barTexture.intensity = +v; paintAll(); }
      else if (f === "btspeed") { c.barTexture = c.barTexture || {}; c.barTexture.speed = +v; paintAll(); }
      else if (f === "btbind") { c.barTexture = c.barTexture || {}; c.barTexture.bindToValue = v; paintAll(); }
      else if (f === "btcap") { c.barTexture = c.barTexture || {}; c.barTexture.capGlow = v; paintAll(); }
      else if (f === "key") c.metric.key = v;
      else if (f === "agg") c.metric.aggregate = v;
      else if (f === "unit") c.metric.unit = v;
      else if (f === "color") c.color = v;
      else if (f === "tr") c.timeRange = v;
      else if (f === "warn") c.threshold.warn = +v;
      else if (f === "danger") c.threshold.danger = +v;
      else if (f === "line") c.threshold.line = v;
      else if (f === "refresh") c.refreshMs = +v;
      else if (f === "desc") c.description = v;
      else if (f === "castId") { c.castId = v; paintAll(); }
      paintAll();
    };
    const probe = box.querySelector("[data-f=eprobe]");
    if (probe) probe.addEventListener("click", async () => {
      if (!c.embed.url) { status("先填 embed.url"); return; }
      try {
        const r = await PP.api("/api/v1/embed/probe?url=" + encodeURIComponent(c.embed.url));
        c.embed.status = r.embed.status; c.embed.note = r.embed.note;
        if (r.embed.suggestedMode) c.embed.mode = r.embed.suggestedMode === "widget" ? "widget" : r.embed.suggestedMode;
        paintAll();
        status(`探测 ${r.embed.status} → ${r.embed.suggestedMode}（${(r.embed.note || "").slice(0, 40)}）`);
      } catch (err) { status("探测失败：" + err.message); }
    });
  }
  const esc = (s) => String(s).replace(/"/g, "&quot;").replace(/</g, "&lt;");

  // ── 组件库抽屉（B.5：点击加入画布首个空行） ──
  function paintLib() {
    const lib = $("#ed-lib");
    lib.innerHTML = `<span class="ed-lib-title">组件库（B.6 + I.3 + M12 共 ${TYPES.length} 类）</span>` +
      TYPES.map(([t, label]) => `<button class="btn" data-t="${t}">${label} · 默认跨 ${DEF_SPAN[t]} 列</button>`).join("");
    lib.onclick = (ev) => {
      const b = ev.target.closest("button[data-t]"); if (!b) return;
      addComp(b.dataset.t);
    };
  }
  function addComp(type) {
    const comps = ed.layout.components;
    let row = 1;
    for (const c of comps) row = Math.max(row, c.position.row + c.position.rowSpan);
    const n = comps.filter((c) => c.type === type).length + 1;
    const key = DEFAULT_KEY[type] && capSup(DEFAULT_KEY[type]) ? DEFAULT_KEY[type] : firstSupportedKey();
    const isEmbed = EMBED_TYPES.includes(type);
    const isCast = CAST_TYPES.includes(type);
    const c = isEmbed ? {
      id: type + "-" + n + "-" + Date.now().toString(36), type,
      title: (TYPES.find((x) => x[0] === type) || [type, type])[1] + " " + n,
      metric: { key: "cpu.total.util", aggregate: "last", unit: "", processAttribution: false },
      position: { colStart: 1, row, colSpan: DEF_SPAN[type], rowSpan: 1 },
      color: "--data-1", timeRange: "5min",
      threshold: { warn: 0, danger: 0, line: false },
      refreshMs: 1000, description: "",
      // I.3/I.4：嵌入配置（mode 由类型给出，status 探测后填；Web 版 webview 降级 snapshot）
      embed: { mode: EMBED_MODE[type], url: "", status: "unknown", source: typSource(type),
        sandbox: ["allow-scripts", "allow-forms"], allow: "fullscreen",
        refreshMs: 0, pauseWhenHidden: true, renderIntervalMs: 30000, openOriginal: true },
    } : isCast ? {
      id: type + "-" + n + "-" + Date.now().toString(36), type,
      title: (TYPES.find((x) => x[0] === type) || [type, type])[1] + " " + n,
      castId: "", // 空 = 自动选最新活跃 cast；属性面板可改指定
      metric: { key: "cpu.total.util", aggregate: "last", unit: "", processAttribution: false },
      position: { colStart: 1, row, colSpan: DEF_SPAN[type], rowSpan: 1 },
      color: "--data-1", timeRange: "5min",
      threshold: { warn: 0, danger: 0, line: false },
      refreshMs: 1000, description: "",
    } : {
      id: type + "-" + n + "-" + Date.now().toString(36), type,
      title: (TYPES.find((x) => x[0] === type) || [type, type])[1] + " " + n,
      metric: { key, aggregate: "last", unit: unitOf(key), processAttribution: type === "stacked_area" || type === "process_table" },
      position: { colStart: 1, row, colSpan: DEF_SPAN[type], rowSpan: 1 },
      color: "--data-1", timeRange: "5min",
      threshold: { warn: 0, danger: 0, line: type === "line" || type === "value_card" },
      refreshMs: 1000, description: "",
    };
    comps.push(c);
    ed.sel = c.id;
    renderCanvas();
  }
  function typSource(t) {
    return { webview_panel: "webview", snapshot_card: "snapshot", embed_widget: "official_widget", link_card: "link" }[t] || "iframe";
  }
  function unitOf(k) {
    const e = PP.state.caps.get(k);
    if (/temp/.test(k)) return "°C";
    if (/watts|package|\.estimate/.test(k)) return "W";
    if (/util|percent/.test(k)) return "%";
    if (/bytes/.test(k)) return "bytes";
    return e ? "mixed" : "";
  }

  // ── 布局加载 / 列表 / 保存 / 导入导出 / 切换（G.1 /api/v1/layouts） ──
  const tokenUrl = (path) => path + (path.includes("?") ? "&" : "?") + "token=" + encodeURIComponent(PP.getToken());
  async function loadNames() {
    const res = await PP.api("/api/v1/layouts");
    ed.names = res.layouts || [];
    const sel = $("#ed-layout");
    sel.innerHTML = ed.names.map((n) => `<option${n === ed.activeName ? " selected" : ""}>${n}</option>`).join("");
  }
  async function loadLayout(name) {
    ed.activeName = name;
    localStorage.setItem("pulse_layout", name);
    const file = name.replace(/^data:/, "");
    const res = await fetch(tokenUrl("/api/v1/layouts?name=" + encodeURIComponent(file))).then((r) => r.json());
    ed.layout = normalize(res);
    if (PP.setLayoutFlair) PP.setLayoutFlair(ed.layout.flair || null); // N3/J.7：布局 flair → 运行时
    ed.sel = null;
    $("#ed-layout").value = name;
    renderCanvas();
    status(`${name} · ${ed.layout.components.length} 组件 · v${ed.layout.version}`);
  }
  function normalize(L) {
    L.grid = L.grid || { columns: 12, gutter: 16, spanAllowed: [3, 4, 6, 8, 12] };
    L.components = L.components || [];
    L.version = L.version || 1;
    for (const c of L.components) {
      c.position = c.position || { colStart: 1, row: 1, colSpan: 3, rowSpan: 1 };
      c.metric = c.metric || { key: "cpu.total.util", aggregate: "last" };
      c.threshold = c.threshold || { warn: 0, danger: 0, line: false };
      c.color = c.color || "--data-1";
      c.timeRange = c.timeRange || "5min";
      c.refreshMs = c.refreshMs || 1000;
    }
    return L;
  }
  async function save() {
    const L = ed.layout;
    L.version = (L.version || 1) + 1;
    // N3（F.6）：flair 回写布局 JSON——运行时特效档位/overrides/barTexture 随布局保存
    L.flair = L.flair || {};
    if (PP.fxState) {
      const st = PP.fxState();
      L.flair.level = st.level;
      L.flair.overrides = st.overrides;
      if (st.barTexture) L.flair.barTexture = st.barTexture;
    }
    const r = await fetch(tokenUrl("/api/v1/layouts?name=" + encodeURIComponent(L.layoutId)),
      { method: "POST", body: JSON.stringify(L) }).then((r) => r.json());
    status(r.saved ? `已保存 ${r.saved} v${L.version}` : "保存失败");
    await loadNames();
    ed.activeName = "data:" + r.saved;
    localStorage.setItem("pulse_layout", ed.activeName);
    $("#ed-layout").value = ed.activeName;
  }
  function exportJson() {
    const blob = new Blob([JSON.stringify(ed.layout, null, 2)], { type: "application/json" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = ed.layout.layoutId + ".json";
    a.click();
    URL.revokeObjectURL(a.href);
  }
  function importFile(file) {
    file.text().then((t) => {
      try {
        const L = normalize(JSON.parse(t));
        ed.layout = L; ed.sel = null;
        ed.activeName = "data:" + L.layoutId + ".json";
        renderCanvas(); loadNames();
        status(`已导入 ${L.layoutId}（未保存）`);
      } catch (e) { status("导入失败：" + e.message); }
    });
  }
  async function delLayout() {
    const file = ed.activeName.replace(/^data:/, "");
    await fetch(tokenUrl("/api/v1/layouts?name=" + encodeURIComponent(file)), { method: "DELETE" });
    await loadNames();
    if (ed.names.length) await loadLayout(ed.names[0]);
  }
  const status = (t) => { $("#ed-status").textContent = t; };

  // ── 模式切换（顶栏「编辑」/ 侧栏「面板编辑」） ──
  async function setEditing(on) {
    document.body.classList.toggle("editing", on);
    $("#sec-editor").hidden = !on;
    $("#btn-editor").classList.toggle("btn-primary", on);
    clearInterval(ed.timer);
    if (on) {
      if (!ed.booted) {
        ed.booted = true;
        paintLib();
        await loadNames();
        ed.activeName = q.get("layout") || localStorage.getItem("pulse_layout") ||
          ed.names.find((n) => n.endsWith("overview-default.json")) || ed.names[0] || "layouts/overview-default.json";
      }
      if (!ed.layout) await loadLayout(ed.activeName);
      fetchProcs();
      ed.timer = setInterval(() => { paintAll(); fetchProcs(); }, 1000);
    }
  }
  async function fetchProcs() {
    try { ed.procs = (await PP.api("/api/v1/processes")).processes || []; } catch { }
  }

  $("#btn-editor").addEventListener("click", () => setEditing(!document.body.classList.contains("editing")));
  $("#nav-editor").addEventListener("click", (ev) => {
    ev.preventDefault();
    setEditing(true);
  });
  $("#ed-layout").addEventListener("change", (ev) => loadLayout(ev.target.value));
  $("#ed-save").addEventListener("click", save);
  $("#ed-export").addEventListener("click", exportJson);
  $("#ed-del").addEventListener("click", delLayout);
  $("#ed-lib-toggle").addEventListener("click", () => { const l = $("#ed-lib"); l.hidden = !l.hidden; });
  $("#ed-import").addEventListener("click", () => $("#ed-file").click());
  $("#ed-file").addEventListener("change", (ev) => ev.target.files[0] && importFile(ev.target.files[0]));
  if (q.get("edit") === "1") setEditing(true);
  // edtest=1 验收（§6.12）：headless 下用合成 PointerEvent 走一遍拖拽移动/改尺寸/保存，
  // 结果写 #ed-test-result（dump-dom 可取）。真实鼠标手验仍建议浏览器里过一遍。
  if (q.get("edtest")) setTimeout(runEdTest, 2500);
  async function runEdTest() {
    const out = [];
    const pe = (type, x, y, target) => target.dispatchEvent(new PointerEvent(type, {
      clientX: x, clientY: y, bubbles: true, cancelable: true, pointerId: 1, isPrimary: true,
    }));
    const comp = $("#ed-canvas").children[0];
    const c = ed.layout.components.find((x) => x.id === comp.dataset.id);
    const rect = $("#ed-canvas").getBoundingClientRect();
    const pitchX = (rect.width + GUTTER) / 12, pitchY = ROW_H + GUTTER;
    const c0 = c.position.colStart, r0 = c.position.row, s0 = c.position.colSpan;
    // 1) 拖标题栏右移 2 列
    const head = comp.querySelector(".ed-head");
    const hx = rect.left + 40, hy = rect.top + 10;
    pe("pointerdown", hx, hy, head);
    pe("pointermove", hx + pitchX * 2, hy, window);
    pe("pointerup", hx + pitchX * 2, hy, window);
    out.push(`move col ${c0}->${c.position.colStart} row ${r0}->${c.position.row}`);
    // 2) 拖右下角改尺寸（span 吸附 spanAllowed）
    const comp2 = $("#ed-canvas").children[0];
    const c2 = ed.layout.components.find((x) => x.id === comp2.dataset.id);
    const rs = comp2.querySelector(".ed-rs");
    const r2 = comp2.getBoundingClientRect();
    const rx = r2.right - 12, ry = r2.bottom - 12;
    pe("pointerdown", rx, ry, rs);
    pe("pointermove", rx + pitchX * 2, ry + pitchY, window);
    pe("pointerup", rx + pitchX * 2, ry + pitchY, window);
    out.push(`resize span ${s0}->${c2.position.colSpan} rowSpan->${c2.position.rowSpan}`);
    // 3) FX-05 spring：落位 transform 过渡应在（360ms 内查询）
    const nel = document.querySelector('#ed-canvas [data-id="' + c.id + '"]');
    out.push("spring=" + (nel && (nel.style.transition || "").includes("cubic-bezier") ? "on" : "off"));
    // 4) 保存 → 服务端版本 +1
    await save();
    out.push("saved=" + ed.activeName + " v" + ed.layout.version);
    const d = document.createElement("div");
    d.id = "ed-test-result";
    d.textContent = out.join(" | ");
    document.body.append(d);
  }
  // M10 壳通道（H.6/I.6）：app.js shellChannel 经此切换编辑器/布局（模板 = 布局 JSON + 深链组合）
  if (window.PP) PP.shellView = {
    editing: setEditing, load: loadLayout,
    layoutName: () => ed.activeName || "",
    isEditing: () => document.body.classList.contains("editing"),
  };
})();
