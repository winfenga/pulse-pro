// Pulse Pro 前端骨架（SRS 4 章 / 附录 B；WS 协议 G.1；agent L.3）
(() => {
  "use strict";
  const $ = (s) => document.querySelector(s);
  const $$ = (s) => Array.from(document.querySelectorAll(s));
  window.addEventListener("error", (e) => {
    window.__err = (window.__err || "") + " " + (e.filename || "").split("/").pop() + ":" + e.lineno + " " + e.message;
    try { document.title = "ERR " + window.__err; } catch {}
  });

  const params = new URLSearchParams(location.search);
  let token = params.get("token") || localStorage.getItem("pulse_token") || "";
  // M10：壳内同源 iframe 自检（tpl-monitor-wall web-self）依赖 localStorage token——?token= 时持久化
  if (params.get("token")) localStorage.setItem("pulse_token", params.get("token"));
  if (params.get("probe")) setTimeout(() => {
    const ids = ["sec-overview", "sec-attribution", "sec-processes", "sec-capabilities", "sec-agent",
      "sec-nodes", "sec-history", "sec-sessions", "sec-detail", "sec-drill", "sec-editor"];
    let j = ids.map((i) => {
      const el = document.getElementById(i);
      return i + "=" + (el ? Math.round(el.getBoundingClientRect().top + scrollY) + "/" + Math.round(el.offsetHeight) : "?");
    }).join(" ");
    j += " docheight=" + document.documentElement.scrollHeight;
    j += " edcomps=" + document.querySelectorAll("#ed-canvas .ed-comp").length;
    j += " lvl=" + (window.PP ? PP.fxState().level : "?");
    j += " ls=" + (localStorage.getItem("pulse_bartexture") || "-");
    j += " bt=" + (window.PP && PP.barCfg ? JSON.stringify(PP.barCfg({ barTexture: JSON.parse(localStorage.getItem("pulse_bartexture") || "null") })) : "?");
    j += " err=" + (window.__err || "-");
    const d = document.createElement("div");
    d.id = "probe-out"; d.textContent = j; document.body.append(d);
  }, 1200);

  const state = {
    ws: null, reconnects: 0, live: false,
    rangeMs: 300000,
    buffers: {},          // metricKey -> [{ts, v}]
    caps: new Map(),      // metricKey -> CapabilityEntry
    cpuTempKeys: [],      // CPU 温度键（KPI/曲线取最高）
    gpuTempKeys: [],      // GPU 温度键
    lastSeq: 0,
    restLastTs: 0,
    attrSeries: [],      // 进程归因序列（/api/v1/process-history）
    attrKey: "process.cpu.util",
    wsIntervalMs: 1000,  // WS 订阅间隔（FX-11 高频守卫用：≤100ms 自动禁用涟漪）
    casts: new Map(),    // castId -> {meta, lines[], progress, gap}（K.5/K.6：M12 stream/progress 组件数据源）
  };
  const BUF_CAP = 3600;

  // ── KPI 卡定义（4.10 总览页） ──
  // 功耗与温度按 CPU / GPU 分卡（用户口径 2026-12-24）
  const CARDS = [
    { el: "#kpi-cpu", key: "cpu.total.util", fmt: (v) => v.toFixed(1), warn: 75, danger: 90 },
    { el: "#kpi-mem", key: "memory.used.bytes", fmt: (v) => (v / 2 ** 30).toFixed(1), note: "#kpi-mem-note" },
    { el: "#kpi-power", key: "power.cpu.package", fmt: (v) => v.toFixed(1), warn: 65, danger: 90 },
    { el: "#kpi-gpu", key: "power.gpu.0.watts", fmt: (v) => v.toFixed(1), warn: 100, danger: 175 },
    { el: "#kpi-ctemp", key: "__cpu_temp__", fmt: (v) => v.toFixed(1), warn: 75, danger: 90 },
    { el: "#kpi-gtemp", key: "__gpu_temp__", fmt: (v) => v.toFixed(1), warn: 80, danger: 95 },
  ];
  const NA_FALLBACK = {
    "#kpi-power": "power.cpu.package", "#kpi-gpu": "power.gpu.0.watts",
    "#kpi-ctemp": "cooling.cpu.temp_c", "#kpi-gtemp": "gpu.0.temp_c",
  };

  // N10（2.5）：单位偏好 —— localStorage pulse_units：auto/GB/MB/KB（顶栏 select）
  let unitsPref = localStorage.getItem("pulse_units") || "auto";
  function fmtBytes(b) {
    if (unitsPref === "GB") return (b / 2 ** 30).toFixed(2) + " GB";
    if (unitsPref === "MB") return (b / 2 ** 20).toFixed(0) + " MB";
    if (unitsPref === "KB") return (b / 2 ** 10).toFixed(0) + " KB";
    if (b >= 2 ** 30) return (b / 2 ** 30).toFixed(1) + " GB";
    if (b >= 2 ** 20) return (b / 2 ** 20).toFixed(0) + " MB";
    return (b / 2 ** 10).toFixed(0) + " KB";
  }

  function api(path) {
    const sep = path.includes("?") ? "&" : "?";
    return fetch(path + sep + "token=" + encodeURIComponent(token)).then((r) => r.json());
  }
  function apiPost(path, body) {
    const sep = path.includes("?") ? "&" : "?";
    return fetch(path + sep + "token=" + encodeURIComponent(token), {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body || {}),
    }).then((r) => r.json());
  }
  function apiDel(path) {
    const sep = path.includes("?") ? "&" : "?";
    return fetch(path + sep + "token=" + encodeURIComponent(token), { method: "DELETE" })
      .then((r) => r.json());
  }

  // ── 能力清单（5 章：缺失标「不可用」） ──
  async function loadCaps() {
    try {
      const caps = await api("/api/v1/capabilities");
      state.caps = new Map(caps.entries.map((e) => [e.metricKey, e]));
      const temps = caps.entries.filter((e) => e.metricKey.endsWith("temp_c") && e.support === "supported");
      state.cpuTempKeys = temps.filter((e) => /cpu|core|k10|package|tctl|tdie/.test(e.metricKey)).map((e) => e.metricKey);
      state.gpuTempKeys = temps.filter((e) => /gpu|amdgpu|radeon|nvidia/.test(e.metricKey)).map((e) => e.metricKey);
      $("#node-badge").textContent = caps.nodeId;
      $("#platform-badge").textContent = caps.platform + " · " + caps.kernelOrBuild;
      renderCapTable(caps.entries);
      // KPI 卡「不可用」态（5 章：缺失标不可用，不补 0）
      for (const c of CARDS) {
        const card = $(c.el);
        if (c.el === "#kpi-ctemp") { card.classList.toggle("na", !state.cpuTempKeys.length && !(state.caps.get("cooling.cpu.temp_c") || {}).supported); continue; }
        if (NA_FALLBACK[c.el]) {
          const e = state.caps.get(NA_FALLBACK[c.el]);
          card.classList.toggle("na", !e || e.support !== "supported");
        }
      }
      seedHistory();
    } catch (err) {
      console.error("caps", err);
    }
  }

  function renderCapTable(entries) {
    const tb = $("#cap-table tbody");
    tb.innerHTML = entries.map((e) => {
      const ico = e.support === "supported" ? "✓" : e.support === "partial" ? "△" : "✕";
      return `<tr>
        <td class="num-col" style="text-align:left">${e.metricKey}</td>
        <td><span class="support ${e.support}">${ico} ${e.support}</span></td>
        <td class="num-col" style="text-align:left">${e.source}</td>
        <td class="num-col">${e.defaultIntervalMs}ms</td>
        <td style="color:var(--text-secondary)">${e.note || ""}</td>
      </tr>`;
    }).join("");
  }

  // ── WebSocket（G.1：hello/subscribe/samples；重连计数 + 断连横幅） ──
  function connectWS() {
    const proto = location.protocol === "https:" ? "wss" : "ws";
    const url = `${proto}://${location.host}/ws/v1/stream?token=${encodeURIComponent(token)}`;
    const ws = new WebSocket(url);
    state.ws = ws;
    ws.onopen = () => {
      state.live = true;
      $("#live-dot").parentElement.classList.remove("off");
      $("#live-label").textContent = "LIVE";
      $("#conn-banner").hidden = true;
      const keys = Array.from(state.caps.values())
        .filter((e) => e.support === "supported")
        .map((e) => e.metricKey);
      keys.push("power.process.estimate");
      state.wsIntervalMs = 1000;
      ws.send(JSON.stringify({ type: "subscribe", keys, intervalMs: 1000 }));
    };
    ws.onmessage = (ev) => {
      let msg;
      try { msg = JSON.parse(ev.data); } catch { return; }
      if (msg.type === "hello") {
        localStorage.setItem("pulse_token", token);
        state.lastSeq = msg.seq || 0;
        $("#node-status").textContent =
          `node=${msg.nodeId} platform=${msg.platform} seq起点=${msg.seq}`;
        loadAgentSnapshot();
      } else if (msg.type === "samples") {
        state.lastSeq = msg.samples.length ? msg.samples[msg.samples.length - 1].seq : state.lastSeq;
        for (const s of msg.samples) pushSample(s);
        renderAll();
      } else if (msg.type === "alert") {
        // G.1 alert 帧：告警事件即时进告警条（不等 3s 轮询）；FX-04 toast 同步弹
        if (msg.alerts && msg.alerts.length) {
          fxToast((msg.alerts[0].level || "info") + " · " + msg.alerts[0].metricKey +
            (msg.alerts.length > 1 ? " 等 " + msg.alerts.length + " 条" : ""));
        }
        loadAlerts();
      } else if (msg.type === "cast_hello" || msg.type === "cast_chunk" ||
        msg.type === "cast_progress" || msg.type === "cast_end" || msg.type === "cast_gap") {
        castFrame(msg); // M12：cast 帧入 state.casts（stream_panel / progress_panel 数据源）
      }
    };
    ws.onclose = () => {
      state.live = false;
      $("#live-dot").parentElement.classList.add("off");
      $("#live-label").textContent = "OFFLINE";
      state.reconnects++;
      $("#reconnect-count").textContent = String(state.reconnects);
      $("#conn-banner").hidden = false;
      seedHistory();
      setTimeout(connectWS, 2000);
    };
  }

  // ── M12 cast 帧（K.4/K.5/K.6）：cast_hello(cast meta) / cast_chunk(seq 文本) /
  //    cast_progress(进度推断) / cast_end(终态) / cast_gap(丢弃标注)。只入环不渲染总览，
  //    消费方 = 编辑器 stream_panel / progress_panel（paintAll 每秒读 state.casts）。
  function castFrame(m) {
    const id = m.castId || (m.cast && m.cast.castId);
    if (!id) return;
    let c = state.casts.get(id);
    if (!c) {
      c = { id, lines: [], progress: null, gap: null, meta: null, seq: 0 };
      state.casts.set(id, c);
    }
    if (m.type === "cast_hello" && m.cast) {
      c.meta = m.cast;
      if (m.cast.progress) c.progress = m.cast.progress; // hello meta 自带最近进度（K.5）
      // K.4 补帧握手：headless/断连恢复下 WS 存活窗口短 → hello 即 ack 拿全量历史帧
      if (state.ws && state.ws.readyState === 1) {
        state.ws.send(JSON.stringify({ type: "cast_ack", castId: id, lastSeq: 0 }));
      }
    }
    if (m.type === "cast_chunk") {
      c.lines.push({ ts: m.ts, seq: m.seq, ch: m.ch || "o", text: m.text || "" });
      if (c.lines.length > 400) c.lines.splice(0, c.lines.length - 400);
      c.seq = m.seq || c.seq;
      if (c.meta && c.meta.state !== "running") c.meta.state = "running";
    }
    if (m.type === "cast_progress" && m.progress) {
      c.progress = m.progress;
      if (c.meta) c.meta.quality = m.progress.quality || c.meta.quality;
    }
    if (m.type === "cast_end" && m.cast) { c.meta = m.cast; c.ended = true; }
    if (m.type === "cast_gap") c.gap = { from: m.from, to: m.to, reason: m.reason || "dropped" };
    if (state.casts.size > 32) { // 留存上限：只留最近 32 个（K.6 不无限涨）
      for (const k of state.casts.keys()) {
        if (state.casts.size <= 32) break;
        state.casts.delete(k);
      }
    }
  }

  // ── M12：REST 兜底填 state.casts（headless 虚拟时间 vs WS 实时竞态下，
  //     画布首绘不等 hello；与 seedHistory 同思路，2s 轮询保持新鲜）──
  async function loadCasts() {
    try {
      const res = await api("/api/v1/casts");
      for (const c of res.casts || []) {
        let e = state.casts.get(c.castId);
        if (!e) { e = { id: c.castId, lines: [], progress: null, gap: null, meta: null }; state.casts.set(c.castId, e); }
        e.meta = c;
        if (c.progress) e.progress = c.progress;
      }
    } catch { /* 401/断连：下次轮询再试 */ }
  }

  function pushSample(s) {
    if (s.value == null) return; // 缺失值不入曲线（B.5：断线留空不补 0）
    const b = state.buffers[s.metricKey] || (state.buffers[s.metricKey] = []);
    if (b.length && b[b.length - 1].ts === s.ts) return; // 幂等：同 ts 不重复入环
    b.push({ ts: s.ts, v: s.value });
    if (b.length > BUF_CAP) b.splice(0, b.length - BUF_CAP);
  }

  // 启动/断连时用服务端历史预填曲线（headless 截图与断连恢复都受益）
  function seedHistory() {
    const keys = ["cpu.total.util", "memory.used.percent",
      "power.cpu.package", "power.gpu.0.watts",
      "cooling.cpu.temp_c", "gpu.0.temp_c",
      ...state.cpuTempKeys, ...state.gpuTempKeys];
    const now = Date.now();
    api("/api/v1/history?keys=" + keys.join(",") + "&from=" + (now - 300000) + "&to=" + now + "&step=1000")
      .then((res) => {
        let n = 0;
        for (const k of keys) {
          for (const p of (res.series || {})[k] || []) {
            pushSample({ metricKey: k, ts: p.ts, value: p.avg });
            n++;
          }
        }
        if (n) renderAll();
      }).catch(() => {});
  }

  // ── 渲染 ──
  function renderAll() {
    const now = Date.now();
    for (const c of CARDS) {
      const card = $(c.el);
      let v = null;
      if (c.key === "__cpu_temp__" || c.key === "__gpu_temp__") {
        const list = c.key === "__cpu_temp__" ? state.cpuTempKeys : state.gpuTempKeys;
        const fb = c.key === "__cpu_temp__" ? "cooling.cpu.temp_c" : "gpu.0.temp_c";
        const keys = list.length ? list : [fb];
        let mx = null;
        for (const k of keys) {
          const b = state.buffers[k];
          if (b && b.length) {
            const last = b[b.length - 1].v;
            if (mx == null || last > mx) mx = last;
          }
        }
        v = mx;
      } else {
        const b = state.buffers[c.key];
        if (b && b.length) v = b[b.length - 1].v;
      }
      const numEl = card.querySelector(".num");
      if (v == null) {
        if (!card.classList.contains("na")) numEl.textContent = "—";
        continue;
      }
      // tween 插值用「显示值」：内存卡显示 GB（v/2^30），其余即原值
      setKpiNum(numEl, c.fmt(v), c.key === "memory.used.bytes" ? v / 2 ** 30 : v);
      if (c.warn != null) {
        card.style.borderColor = v >= c.danger ? "var(--status-danger)"
          : v >= c.warn ? "var(--status-warn)" : "var(--border-subtle)";
      }
    }
    const memPct = state.buffers["memory.used.percent"];
    if (memPct && memPct.length) $("#kpi-mem-note").textContent = "占比 " + memPct[memPct.length - 1].v.toFixed(1) + "%";
    $("#last-update").textContent = new Date().toLocaleTimeString("zh-CN", { hour12: false });
    // 功耗 / 温度双系列图（CPU 与 GPU 分开，统一时间轴）
    const cpuT = state.cpuTempKeys[0] || "cooling.cpu.temp_c";
    const gpuT = state.gpuTempKeys[0] || "gpu.0.temp_c";
    drawChart($("#chart-cpu"), [
      { key: "power.cpu.package", color: cssv("--data-1", "#33BBEE"), label: "CPU W" },
      { key: "power.gpu.0.watts", color: cssv("--data-5", "#44AA99"), label: "GPU W" },
    ], "W", 65, 90);
    drawChart($("#chart-temp"), [
      { key: cpuT, color: cssv("--data-2", "#0077BB"), label: "CPU °C" },
      { key: gpuT, color: cssv("--data-error", "#EE6677"), label: "GPU °C" },
    ], "C", 75, 90);
    drawSparks(); // N18：KPI 卡内 Sparkline（90 点窗口）
  }

  function windowed(key) {
    const b = state.buffers[key] || [];
    const cut = Date.now() - state.rangeMs;
    return b.filter((p) => p.ts >= cut);
  }

  // 多系列折线（B.5：统一时间轴、图例靠近图表右上、阈值虚线+状态色+文字）
  const chartDrawn = {};
  function drawChart(canvas, series, unit, warn, danger, prog) {
    // FX-03（F.3）：曲线首屏绘线 1.2s 展开（仅首次加载，刷新不重播）
    if (prog == null) {
      prog = 1;
      if (fxOn("FX-03") && !chartDrawn[canvas.id]) {
        chartDrawn[canvas.id] = true;
        const t0f = performance.now();
        const anim = (t) => {
          const u = Math.min(1, (t - t0f) / 1200);
          drawChart(canvas, series, unit, warn, danger, u);
          if (u < 1) requestAnimationFrame(anim);
        };
        requestAnimationFrame(anim);
      }
    }
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const W = canvas.clientWidth || 800, H = canvas.clientHeight || 320;
    canvas.width = W * dpr; canvas.height = H * dpr;
    const ctx = canvas.getContext("2d");
    ctx.scale(dpr, dpr);
    ctx.clearRect(0, 0, W, H);
    const padL = 44, padB = 20, padT = 26;
    // N10（B.5）：混合单位双轴 —— series.axis==="r" 走右轴（独立刻度 + 右侧刻度文字）
    const rightSeries = series.filter((s) => s.axis === "r");
    const leftSeries = series.filter((s) => s.axis !== "r");
    const padR = rightSeries.length ? 46 : 10;
    const all = [];
    for (const s of series) all.push(...windowed(s.key));
    const scaleOf = (ss) => {
      const pts = [];
      for (const s of ss) pts.push(...windowed(s.key));
      let lo = 0, hi = 100;
      if (pts.length) {
        lo = Math.min(...pts.map((p) => p.v)); hi = Math.max(...pts.map((p) => p.v));
        if (hi - lo < 1e-6) hi = lo + 1;
        const pad = (hi - lo) * 0.15; lo -= pad; hi += pad;
        if (lo > 0 && warn == null) lo = 0;
      }
      return { lo, hi };
    };
    const LS = scaleOf(leftSeries.length ? leftSeries : series);
    const RS = rightSeries.length ? scaleOf(rightSeries) : null;
    const lo = LS.lo, hi = LS.hi, rlo = RS ? RS.lo : 0, rhi = RS ? RS.hi : 1;
    const yOf = (s, v) => {
      const sc = s.axis === "r" && RS ? { lo: rlo, hi: rhi } : { lo, hi };
      return padT + (H - padT - padB) * (sc.hi - v) / (sc.hi - sc.lo);
    };
    // 网格（仅水平、1px 描边色，随主题）
    ctx.strokeStyle = cssv("--border-subtle", "#242C3D"); ctx.lineWidth = 1;
    ctx.font = "12px ui-monospace, Menlo, Consolas, monospace";
    ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
    // N10：大数量级刻度紧凑化（bps 等原始值 1.4e8 不撑爆轴）
    const fmtTick = (v) => Math.abs(v) >= 1e9 ? (v / 1e9).toFixed(1) + "G"
      : Math.abs(v) >= 1e6 ? (v / 1e6).toFixed(1) + "M"
      : Math.abs(v) >= 1e4 ? (v / 1e3).toFixed(0) + "k" : v.toFixed(Math.abs(v) >= 100 ? 0 : 1);
    for (let i = 0; i <= 4; i++) {
      const y = padT + (H - padT - padB) * i / 4;
      ctx.beginPath(); ctx.moveTo(padL, y); ctx.lineTo(W - padR, y); ctx.stroke();
      ctx.fillText(fmtTick(hi - (hi - lo) * i / 4), 4, y + 4);
    }
    if (RS) {
      for (let i = 0; i <= 4; i++) {
        const y = padT + (H - padT - padB) * i / 4;
        ctx.fillText(fmtTick(rhi - (rhi - rlo) * i / 4), W - padR + 4, y + 4);
      }
    }
    const drawTh = (tv, col, label) => {
      if (tv == null || tv < lo || tv > hi) return;
      const y = padT + (H - padT - padB) * (hi - tv) / (hi - lo);
      ctx.save(); ctx.setLineDash([4, 4]); ctx.strokeStyle = col; ctx.lineWidth = 1;
      ctx.beginPath(); ctx.moveTo(padL, y); ctx.lineTo(W - padR, y); ctx.stroke();
      ctx.fillStyle = col; ctx.fillText(label, W - padR - 46, y - 4); ctx.restore();
    };
    drawTh(warn, cssv("--status-warn", "#FAAD14"), "warn");
    drawTh(danger, cssv("--status-danger", "#F5222D"), "danger");
    // 统一时间轴（B.5）
    let t0 = Infinity, t1 = -Infinity;
    for (const p of all) { if (p.ts < t0) t0 = p.ts; if (p.ts > t1) t1 = p.ts; }
    const span = Math.max(t1 - t0, 1);
    const fx11Pts = []; // FX-11：各系列最新点位置（涟漪锚点）
    for (const s of series) {
      let pts = windowed(s.key);
      if (prog < 1) pts = pts.slice(0, Math.max(2, Math.ceil(pts.length * prog)));
      if (pts.length > 1) {
        ctx.strokeStyle = s.color; ctx.lineWidth = 2; ctx.beginPath();
        if (fxOn("FX-10")) { ctx.shadowBlur = 8; ctx.shadowColor = s.color; }
        pts.forEach((p, i) => {
          const x = padL + (W - padL - padR) * (p.ts - t0) / span;
          const y = yOf(s, p.v);
          i === 0 ? ctx.moveTo(x, y) : ctx.lineTo(x, y);
        });
        ctx.stroke();
        if (fxOn("FX-10")) ctx.shadowBlur = 0;
        const lp = pts[pts.length - 1];
        const x = padL + (W - padL - padR) * (lp.ts - t0) / span;
        const y = yOf(s, lp.v);
        ctx.fillStyle = s.color; ctx.beginPath(); ctx.arc(x, y, 3, 0, 7); ctx.fill();
        fx11Pts.push({ x, y, color: s.color, ts: lp.ts });
      }
    }
    // FX-12（F.3）：时间轴扫光游标指示最新数据位置
    if (fxOn("FX-12") && all.length) {
      let mx = -Infinity;
      for (const p of all) if (p.ts > mx) mx = p.ts;
      const cx = padL + (W - padL - padR) * (mx - t0) / span;
      ctx.save(); ctx.globalAlpha = 0.18;
      ctx.strokeStyle = cssv("--data-1", "#33BBEE"); ctx.lineWidth = 1;
      ctx.beginPath(); ctx.moveTo(cx, padT); ctx.lineTo(cx, H - padB); ctx.stroke();
      ctx.restore();
    }
    // 图例（靠近图表、右上）
    let lx = padL + 8;
    ctx.font = "11px ui-monospace, Menlo, Consolas, monospace";
    for (const s of series) {
      ctx.fillStyle = s.color; ctx.fillRect(lx, 8, 10, 3);
      ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
      ctx.fillText(s.label, lx + 14, 12);
      lx += 14 + ctx.measureText(s.label).width + 16;
    }
    if (!all.length) {
      ctx.fillStyle = cssv("--text-disabled", "#525B6E");
      ctx.fillText("暂无数据（等待 WebSocket 推送）", padL + 8, H / 2);
    }
    ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
    ctx.fillText(unit || "", padL, H - 6);
    if (RS) ctx.fillText(rightSeries.map((s) => s.unit || "").join("/"), W - padR + 4, H - 6);
    // FX-11（F.3）：最新点 350ms 涟漪扩散；高频模式（≤100ms）自动禁用避免刷屏。
    // 按最新 ts 去重：同一数据帧只起一圈。
    if (fxOn("FX-11") && prog >= 1 && (state.wsIntervalMs || 1000) > 100 && fx11Pts.length && !fxPerf.degraded) {
      let mxTs = -Infinity;
      for (const p of all) if (p.ts > mxTs) mxTs = p.ts;
      if (canvas._fx11Ts !== mxTs) {
        canvas._fx11Ts = mxTs;
        const rect = canvas.getBoundingClientRect();
        for (const rp of fx11Pts) fxRipple(rect.left + rp.x, rect.top + rp.y, rp.color);
      }
    }
  }
  // FX-11 涟漪元素：fixed 定位在数据点处，350ms scale+fade（仅 transform/opacity，F.4）
  function fxRipple(left, top, color) {
    const d = document.createElement("div");
    d.className = "fx-ripple";
    d.style.left = left + "px";
    d.style.top = top + "px";
    d.style.borderColor = color;
    document.body.append(d);
    if (FX_HOLD) { // fxdemo=1：截图保持，只留最新 8 圈
      // 动画 forwards 末态透明 → hold 模式改静态可见（环停在数据点上）
      d.style.animation = "none";
      d.style.transform = "scale(1)";
      d.style.opacity = ".5";
      const old = document.querySelectorAll(".fx-ripple");
      if (old.length > 8) old[0].remove();
      return;
    }
    d.addEventListener("animationend", () => d.remove());
    setTimeout(() => d.remove(), 700); // 兜底：animationend 未触发也清理
  }

  // ── REST 轮询兜底：WS 断连/冻结时数据仍可达（B.5 断连状态设计） ──
  function loadMetricsREST() {
    api("/api/v1/metrics").then((res) => {
      let maxTs = 0;
      for (const s of res.samples || []) {
        if (s.ts > maxTs) maxTs = s.ts;
        pushSample(s);
      }
      if (maxTs > state.restLastTs) {
        state.restLastTs = maxTs;
        renderAll();
      }
    }).catch(() => {});
  }

  // ── 进程表（2s 轮询；B.3 等宽右对齐；N13 虚拟滚动；J.7 Flame Bar 条内纹理） ──
  const PROC_ROW_H = 28;
  async function loadProcs() {
    try {
      const res = await api("/api/v1/processes");
      const sortKey = ($("#proc-sort") || {}).value || "cpuPercent";
      const val = (p) => sortKey === "ioTotal"
        ? ((p.ioReadBytes || 0) + (p.ioWriteBytes || 0)) : (p[sortKey] || 0);
      state.procList = (res.processes || []).slice().sort((a, b) => val(b) - val(a));
      state.procFlame = barCfg({ barTexture: globalBt() || (flairSrc && flairSrc.barTexture) || null });
      renderProcWindow();
    } catch { /* 断连时保留旧表 */ }
  }
  function procRow(p) {
    const fc = state.procFlame;
    const bar = fc ? `<span class="track bt-mini" title="J.7 ${fc.preset}"><span class="fill bt-fill bt-${fc.preset}" style="width:${Math.min(100, p.cpuPercent)}%;--bt-i:${fc.intensity};--bt-speed:${fc.speed}"></span></span>` : "";
    return `<tr><td class="num-col" style="text-align:left">${p.pid}</td>
         <td>${p.name}</td>
         <td class="num-col">${p.cpuPercent.toFixed(1)}${bar}</td>
         <td class="num-col">${fmtBytes(p.memRssBytes)}</td>
         <td class="num-col">${p.memPssBytes ? fmtBytes(p.memPssBytes) : "—"}</td>
         <td class="num-col">${p.threads || 0}</td>
         <td class="num-col">${fmtBytes((p.ioReadBytes || 0) + (p.ioWriteBytes || 0))}</td>
         <td title="${(p.cmdline || "").replace(/"/g, "&quot;")}">${p.cmdline || ""}</td></tr>`;
  }
  // N13：虚拟滚动 —— 480px 容器只渲染可见窗口 + 上下占位行（行高锁定 PROC_ROW_H）
  function renderProcWindow() {
    const wrap = $("#proc-wrap"), tb = $("#proc-table tbody");
    if (!wrap || !tb) return;
    const list = state.procList || [];
    if (!list.length) { tb.innerHTML = `<tr><td colspan="8" class="empty">无进程数据</td></tr>`; return; }
    const vis = Math.ceil((wrap.clientHeight || 480) / PROC_ROW_H) + 6;
    const start = Math.max(0, Math.floor(wrap.scrollTop / PROC_ROW_H) - 3);
    const end = Math.min(list.length, start + vis);
    let html = start ? `<tr class="vt-spacer" style="height:${start * PROC_ROW_H}px"></tr>` : "";
    html += list.slice(start, end).map(procRow).join("");
    if (end < list.length) html += `<tr class="vt-spacer" style="height:${(list.length - end) * PROC_ROW_H}px"></tr>`;
    tb.innerHTML = html;
  }

  // ── 告警（2.3 / L.3：分级 + 图标/文字 + 人话解释 + 静音） ──
  const ALERT_META = {
    critical: { ico: "▲", cls: "critical", label: "严重" },
    warn: { ico: "⚠", cls: "warn", label: "警告" },
    info: { ico: "ℹ", cls: "info", label: "提示" },
  };
  let alertCache = { active: [], recent: [] };
  async function loadAlerts() {
    try {
      const res = await api("/api/v1/alerts");
      if (res.enabled === false) {
        $("#alert-summary").textContent = "告警引擎未启用";
        return;
      }
      alertCache = res;
      renderAlerts(res);
    } catch { /* 断连保留旧值 */ }
  }
  function renderAlerts(res) {
    const act = res.active || [];
    const box = $("#alert-list");
    const counts = { critical: 0, warn: 0, info: 0 };
    for (const a of act) counts[a.level] = (counts[a.level] || 0) + 1;
    $("#alert-summary").textContent = act.length
      ? `活动 ${act.length} 条（严重 ${counts.critical} / 警告 ${counts.warn} / 提示 ${counts.info}）`
      : "正常 · 无活动告警";
    if (!act.length) {
      box.innerHTML = `<div class="alert-item ok"><span class="icon">✓</span><span>正常 · 无活动告警</span></div>`;
      return;
    }
    box.innerHTML = act.slice(0, 8).map((a) => {
      const m = ALERT_META[a.level] || ALERT_META.info;
      return `<div class="alert-item ${m.cls}">
        <span class="icon">${m.ico}</span>
        <span class="alert-body">
          <span class="alert-head"><b>${m.label}</b> · ${a.metricKey} · ${a.value.toFixed(1)}${unitOf(a)}（阈值 ${a.threshold.toFixed(1)}${unitOf(a)}）${a.durationS ? " · 持续 " + a.durationS + "s" : ""}${a.muted ? " · 已静音" : ""}</span>
          <span class="alert-msg">${a.message || ""}</span>
        </span>
        <button class="btn btn-xs" data-mute="${a.id}" title="静音该规则（2.3）">${a.muted ? "取消" : "静音"}</button>
      </div>`;
    }).join("");
    box.querySelectorAll("[data-mute]").forEach((b) => b.addEventListener("click", () => {
      const id = b.dataset.mute;
      const cur = (alertCache.active || []).find((a) => a.id === id);
      api("/api/v1/alerts?action=" + (cur && cur.muted ? "unmute" : "mute") + "&id=" + encodeURIComponent(id))
        .then(loadAlerts);
    }));
  }
  function unitOf(a) {
    return a.unit === "percent" || a.unit === "percent_capacity" ? "%" : (a.unit ? " " + a.unit : "");
  }

  // ── M5 多机总览（2.6 / G.1）：5s 轮询 /api/v1/nodes，来源如实标注 ──
  const ORIGIN_COL = { self: "var(--status-ok,#1AC26A)", push: "var(--data-1,#33BBEE)",
    pull: "var(--data-5,#44AA99)", mdns: "var(--data-2,#0077BB)" };
  async function loadNodes() {
    try {
      const res = await api("/api/v1/nodes");
      const nodes = res.nodes || [];
      $("#node-summary").textContent = `共 ${nodes.length} 个节点`;
      // §6.14④：历史回看 node 下拉同步节点列表（本机/对端/全部）
      const hs = $("#hist-node");
      if (hs) {
        const keep = hs.value;
        hs.innerHTML = `<option value="">本机</option><option value="*">全部节点</option>`
          + nodes.filter((n) => n.nodeId && n.nodeId !== res.self)
            .map((n) => `<option value="${n.nodeId}">${n.nodeId}</option>`).join("");
        if ([...hs.options].some((o) => o.value === keep)) hs.value = keep;
      }
      const fmt1 = (v) => v == null ? "—" : v.toFixed(1);
      const rows = nodes.map((n) => {
        const ago = Math.max(0, Math.round((Date.now() - n.lastSeen) / 1000));
        const oc = ORIGIN_COL[n.origin] || "var(--text-secondary)";
        return `<tr><td>${n.nodeId}${n.nodeId === res.self ? " ★" : ""}</td>
          <td><span style="color:${oc}">● ${n.origin}</span></td>
          <td>${n.platform || "—"}</td>
          <td class="num-col">${fmt1(n.cpuUtil)}</td>
          <td class="num-col">${fmt1(n.memUsedPercent)}</td>
          <td class="num-col">${fmt1(n.powerCpu)}</td>
          <td class="num-col">${fmt1(n.cpuTemp)}</td>
          <td class="num-col">${fmt1(n.gpuTemp)}</td>
          <td class="num-col">${n.alerts == null ? "?" : n.alerts}</td>
          <td class="num-col">${n.processCount}</td>
          <td>${n.topProcess || "—"}</td>
          <td style="color:var(--text-secondary)">${n.url || "—"}</td>
          <td class="num-col">${ago}s 前</td></tr>`;
      });
      $("#node-table tbody").innerHTML = rows.length ? rows.join("")
        : `<tr><td colspan="13" class="empty">无节点（汇总未启用时用「添加」手动接一台）</td></tr>`;
      state.nodeList = nodes;
      renderNodeCards(nodes, res.self); // B.7 多机卡片网格（点卡片 → 侧滑面板）
    } catch { /* 断连保留旧表 */ }
  }

  // ── M5 历史回看（2.5）：键 + 范围 → /api/v1/history，回报 source/warnings ──
  async function loadHistory() {
    const key = $("#hist-key").value;
    const ms = Number($("#hist-range").value);
    const node = ($("#hist-node") || {}).value || "";
    const now = Date.now(), from = now - ms;
    const step = ms <= 3600000 ? 5000 : ms <= 21600000 ? 60000 : 300000;
    try {
      const res = await api("/api/v1/history?keys=" + encodeURIComponent(key)
        + "&from=" + from + "&to=" + now + "&step=" + step + "&node=" + encodeURIComponent(node));
      const pts = ((res.series || {})[key]) || [];
      const srcTxt = Object.entries(res.source || {}).map(([k, v]) => `${k}=${v}`).join(", ");
      $("#hist-status").textContent = `source=${srcTxt || "?"} · ${pts.length} 点`
        + (res.warnings && res.warnings.length ? " · " + res.warnings.join("；") : "");
      drawHistory(pts);
    } catch { $("#hist-status").textContent = "查询失败"; }
  }
  function drawHistory(pts) {
    const canvas = $("#chart-history"); if (!canvas) return;
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const W = canvas.clientWidth || 900, H = 260;
    canvas.width = W * dpr; canvas.height = H * dpr;
    const ctx = canvas.getContext("2d"); ctx.scale(dpr, dpr); ctx.clearRect(0, 0, W, H);
    const padL = 52, padB = 22, padT = 20, padR = 12;
    ctx.font = "12px ui-monospace, Menlo, Consolas, monospace";
    if (pts.length < 2) {
      ctx.fillStyle = cssv("--text-disabled", "#525B6E");
      ctx.fillText("该范围暂无数据", padL + 8, H / 2);
      return;
    }
    const t0 = pts[0].ts, span = Math.max(pts[pts.length - 1].ts - t0, 1);
    let lo = Math.min(...pts.map((p) => p.avg)), hi = Math.max(...pts.map((p) => p.avg));
    if (hi - lo < 1e-6) hi = lo + 1;
    const pad = (hi - lo) * 0.15; lo -= pad; hi += pad; if (lo > 0) lo = 0;
    ctx.strokeStyle = cssv("--border-subtle", "#242C3D"); ctx.lineWidth = 1;
    ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
    for (let i = 0; i <= 4; i++) {
      const y = padT + (H - padT - padB) * i / 4;
      ctx.beginPath(); ctx.moveTo(padL, y); ctx.lineTo(W - padR, y); ctx.stroke();
      ctx.fillText((hi - (hi - lo) * i / 4).toFixed(1), 4, y + 4);
    }
    ctx.strokeStyle = cssv("--data-1", "#33BBEE"); ctx.lineWidth = 2; ctx.beginPath();
    pts.forEach((p, i) => {
      const x = padL + (W - padL - padR) * (p.ts - t0) / span;
      const y = padT + (H - padT - padB) * (hi - p.avg) / (hi - lo);
      i ? ctx.lineTo(x, y) : ctx.moveTo(x, y);
    });
    ctx.stroke();
    ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
    ctx.fillText($("#hist-key").value, padL, H - 6);
  }

  // ── M6 会话（G.1 /api/v1/sessions）：10s 轮询列表 + 新开/删除/回放链接 ──
  // FX-01（F.3）：KPI 数字 550ms tween 滚动到新值（仅视觉插值，读数不变）
  function setKpiNum(el, text, num) {
    // FX-16（F.3）：大屏模式（KPI ≥48px）数字翻页式切换；翻页期间旧值仍可读
    if (document.body.classList.contains("bigscreen") && fxOn("FX-16")) {
      flipKpi(el, text, num);
      return;
    }
    el.classList.remove("skeleton"); // N18：首帧数据到 → 撤骨架屏
    if (!fxOn("FX-01")) { el.textContent = text; return; }
    const from = parseFloat(el.dataset.v);
    const to = num;
    el.dataset.v = String(to);
    if (isNaN(from)) { el.textContent = text; return; }
    const t0 = performance.now();
    const step = (t) => {
      const u = Math.min(1, (t - t0) / 550);
      el.textContent = (from + (to - from) * u).toFixed(1);
      if (u < 1) requestAnimationFrame(step);
    };
    requestAnimationFrame(step);
  }
  // FX-16 翻页：旧值翻出（可读，渐隐不完全）→ 新值翻入。transform+opacity，不触发布局。
  function flipKpi(el, text, num) {
    const from = parseFloat(el.dataset.v);
    el.dataset.v = String(num);
    if (isNaN(from) || from === num) { el.textContent = text; return; }
    el.classList.remove("fx-flip-out", "fx-flip-in");
    void el.offsetWidth;
    el.classList.add("fx-flip-out");
    if (FX_HOLD) { // 截图保持：停在翻出态（旧值可读，SRS F.3），250ms 后换新值文字
      // 动画 forwards 末态易受 headless 时间线影响 → hold 模式改静态翻出角
      el.style.animation = "none";
      el.style.transform = "perspective(600px) rotateX(-70deg)";
      el.style.opacity = ".55";
      setTimeout(() => { el.textContent = text; }, 250);
      return;
    }
    setTimeout(() => { // fxdemo=1 时翻页态保持 2.5s，截图可捕获
      el.textContent = text;
      el.classList.remove("fx-flip-out");
      el.classList.add("fx-flip-in");
      setTimeout(() => el.classList.remove("fx-flip-in"), FX_HOLD ? 2500 : 300);
    }, FX_HOLD ? 2500 : 200);
  }

  // ── F 附录 FX 特效层（M6 / F.3 F.4 F.6）──
  // off | subtle | cinematic；overrides（localStorage pulse_fx_overrides，如 {"FX-09":false}）优先于档位表。
  const FX_SUBTLE = ["FX-01", "FX-02", "FX-03", "FX-04", "FX-05"];
  // fxdemo=1：验收/截图用——瞬态特效（FX-11 涟漪 / FX-16 翻页）保持可见，避免 headless
  // 虚拟时间截止点与 350/440ms 生命周期竞态抓不到。
  const FX_HOLD = !!params.get("fxdemo");
  const fx = { level: "off", bg: null, raf: 0, lastDraw: 0 };
  function fxOn(id) {
    let ov = {};
    try { ov = JSON.parse(localStorage.getItem("pulse_fx_overrides") || "{}"); } catch {}
    if (id in ov) return !!ov[id];
    if (fx.level === "cinematic") return true;
    return fx.level === "subtle" && FX_SUBTLE.includes(id);
  }
  function fxApply() {
    document.documentElement.dataset.fx = fx.level;
    if (FX_HOLD) document.documentElement.classList.add("fx-hold"); // 截图模式：关 FX-02 进场（headless 动画时间线不随虚拟时间走）
    const b = $("#btn-fx");
    if (b) b.textContent = "FX " + fx.level;
    const ft = $("#fx-tier");
    if (ft) ft.textContent = fx.level + (fxPerf.degraded ? " · 降级" : "");
    let i = 0;
    for (const el of $$(".card, .kpi-card")) el.style.setProperty("--fx-i", String(i++));
    if (fxOn("FX-06")) fxStartBg(); else fxStopBg();
  }
  // FX-06/07/08 背景层：网格慢平移 + 粒子 ≤120（≤2px、opacity ≤.15）+ 扫描线（≤.05）；30fps 上限
  function fxStartBg() {
    if (fx.bg) return;
    const cv = document.createElement("canvas");
    cv.id = "fx-bg";
    document.body.prepend(cv);
    fx.bg = cv;
    const ctx = cv.getContext("2d");
    let parts = null;
    const loop = (t) => {
      fx.raf = requestAnimationFrame(loop);
      if (t - fx.lastDraw < (fxPerf.degraded ? 66 : 33)) return; // N19：降级 → 背景 15fps
      fx.lastDraw = t;
      const W = innerWidth, H = innerHeight;
      cv.width = W; cv.height = H;
      ctx.clearRect(0, 0, W, H);
      const off = (t / 80) % 48;
      ctx.strokeStyle = cssv("--border-subtle", "#242C3D");
      ctx.globalAlpha = 0.06;
      ctx.lineWidth = 1;
      for (let x = -48 + off; x < W; x += 48) { ctx.beginPath(); ctx.moveTo(x, 0); ctx.lineTo(x, H); ctx.stroke(); }
      for (let y = -48 + off; y < H; y += 48) { ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(W, y); ctx.stroke(); }
      if (!parts) parts = Array.from({ length: fxPerf.degraded ? 40 : 120 }, () => ({ // N19：粒子 120→40
        x: Math.random() * W, y: Math.random() * H,
        vx: (Math.random() - .5) * .12, vy: (Math.random() - .5) * .12 }));
      ctx.fillStyle = cssv("--data-1", "#33BBEE");
      ctx.globalAlpha = 0.15;
      for (const p of parts) {
        p.x = (p.x + p.vx + W) % W; p.y = (p.y + p.vy + H) % H;
        ctx.fillRect(p.x, p.y, 2, 2);
      }
      ctx.globalAlpha = 0.05;
      ctx.fillRect(0, (t / 40) % H, W, 1);
      ctx.globalAlpha = 1;
    };
    fx.raf = requestAnimationFrame(loop);
  }
  function fxStopBg() {
    cancelAnimationFrame(fx.raf); fx.raf = 0;
    if (fx.bg) { fx.bg.remove(); fx.bg = null; }
  }
  // FX-05（F.3）：拖拽落位 spring（位移仅 transform，不触发布局重排）
  function fxSpring(el, dx, dy) {
    if (!el || !fxOn("FX-05")) return;
    el.style.transition = "none";
    el.style.transform = `translate(${dx}px, ${dy}px)`;
    void el.offsetWidth;
    el.style.transition = "transform .32s cubic-bezier(.34,1.56,.64,1)";
    el.style.transform = "translate(0, 0)";
    setTimeout(() => { el.style.transition = ""; }, 360);
  }
  // FX-04（F.3）：toast 模糊进场（slide + blur 6px→0）
  function fxToast(text) {
    if (!fxOn("FX-04")) return;
    let box = $("#fx-toast");
    if (!box) {
      box = document.createElement("div");
      box.id = "fx-toast";
      document.body.append(box);
    }
    const d = document.createElement("div");
    d.className = "fx-toast-item";
    d.textContent = text;
    box.append(d);
    setTimeout(() => d.remove(), 4000);
  }

  // ── M9 前端：Flame Bar（附录 J FX-18~26）+ N3/N10/N13/N14/N18/N19 + B.7 页面 ──
  // J.5/J.7 barTexture 三层解析：组件级 > 全局（localStorage pulse_bartexture）> 布局 flair；
  // FX 档位门控：off→null · subtle→energy/stripes · cinematic→全 8 预设；FX-26 端点燃烧帽随 capGlow。
  const FLAME_PRESETS = ["flame", "magma", "energy", "embers", "liquid", "arc", "stripes", "heat"];
  const FLAME_ALLOW = { off: [], subtle: ["energy", "stripes"], cinematic: FLAME_PRESETS };
  let flairSrc = null; // 当前布局 flair（editor.js loadLayout → PP.setLayoutFlair）
  function layoutFlair() { return flairSrc; }
  function globalBt() {
    try { return JSON.parse(localStorage.getItem("pulse_bartexture") || "null"); } catch { return null; }
  }
  function barCfg(c) {
    const bt = (c && c.barTexture && c.barTexture.preset && c.barTexture.preset !== "off") ? c.barTexture
      : (globalBt() || (flairSrc && flairSrc.barTexture) || null);
    if (!bt || !bt.preset || bt.preset === "off") return null;
    if (!FLAME_ALLOW[fx.level].includes(bt.preset)) return null;
    return { preset: bt.preset, intensity: bt.intensity ?? 0.6, speed: bt.speed ?? 1,
      capGlow: bt.capGlow !== false, bindToValue: !!bt.bindToValue };
  }
  function fxState() {
    let ov = {};
    try { ov = JSON.parse(localStorage.getItem("pulse_fx_overrides") || "{}"); } catch {}
    return { level: fx.level, overrides: ov, barTexture: globalBt() || (flairSrc && flairSrc.barTexture) || null };
  }

  // N19（F.4）：fps 监控 —— <24fps 且布局 autoDegrade → 降级（粒子 120→40、背景 15fps、涟漪关）
  const fxPerf = { fps: 60, degraded: false };
  (function fpsLoop() {
    let last = performance.now(), n = 0, acc = 0;
    const loop = (t) => {
      requestAnimationFrame(loop);
      n++; acc += t - last; last = t;
      if (acc >= 1000) {
        fxPerf.fps = n * 1000 / acc; n = 0; acc = 0;
        const auto = !(flairSrc && flairSrc.performance && flairSrc.performance.autoDegrade === false);
        fxPerf.degraded = fx.level !== "off" && auto && fxPerf.fps < 24;
        const ft = $("#fx-tier");
        if (ft) ft.textContent = fx.level + (fxPerf.degraded ? " · 降级" : "");
      }
    };
    requestAnimationFrame(loop);
  })();

  // N14：高对比模式（F.5）+ ARIA 可达名
  function applyContrast(on) {
    if (on) document.documentElement.dataset.contrast = "high";
    else delete document.documentElement.dataset.contrast;
    localStorage.setItem("pulse_contrast", on ? "1" : "0");
    const b = $("#btn-contrast");
    if (b) b.textContent = on ? "对比 ✓" : "对比";
    renderAll(); drawStacked();
  }
  function ariaPass() {
    for (const s of $$(".card")) {
      const t = s.querySelector(".card-title");
      if (t) s.setAttribute("aria-label", t.textContent.trim());
    }
    for (const cv of $$("canvas")) {
      if (!cv.getAttribute("aria-label")) cv.setAttribute("aria-label", cv.dataset.key || cv.id || "chart");
      if (!cv.getAttribute("role")) cv.setAttribute("role", "img");
    }
    const nav = $("#sidebar");
    if (nav) nav.setAttribute("aria-label", "分区导航");
  }

  // N18：KPI Sparkline（90 点窗口迷你曲线 + 面积淡fill）
  function lastVal(k) { const b = state.buffers[k]; return b && b.length ? b[b.length - 1].v : null; }
  function sparkPts(key) {
    if (key === "__cpu_temp__" || key === "__gpu_temp__") {
      const list = key === "__cpu_temp__" ? state.cpuTempKeys : state.gpuTempKeys;
      const keys = list.length ? list : [key === "__cpu_temp__" ? "cooling.cpu.temp_c" : "gpu.0.temp_c"];
      const m = new Map();
      for (const k of keys) for (const p of windowed(k)) m.set(p.ts, Math.max(m.get(p.ts) ?? -Infinity, p.v));
      return Array.from(m, ([ts, v]) => ({ ts, v })).sort((a, b) => a.ts - b.ts).slice(-90);
    }
    return windowed(key).slice(-90);
  }
  function drawSparks() {
    for (const cv of $$(".kpi-spark")) {
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      const W = cv.clientWidth || 220, H = cv.clientHeight || 26;
      if (!W || !H) continue;
      cv.width = W * dpr; cv.height = H * dpr;
      const ctx = cv.getContext("2d");
      ctx.scale(dpr, dpr); ctx.clearRect(0, 0, W, H);
      const pts = sparkPts(cv.dataset.key);
      if (pts.length < 2) continue;
      const t0 = pts[0].ts, span = Math.max(pts[pts.length - 1].ts - t0, 1);
      let lo = Math.min(...pts.map((p) => p.v)), hi = Math.max(...pts.map((p) => p.v));
      if (hi - lo < 1e-6) hi = lo + 1;
      const pad = (hi - lo) * 0.2; lo -= pad; hi += pad;
      ctx.beginPath();
      pts.forEach((p, i) => {
        const x = (p.ts - t0) / span * (W - 2) + 1;
        const y = H - 2 - (p.v - lo) / (hi - lo) * (H - 4);
        i ? ctx.lineTo(x, y) : ctx.moveTo(x, y);
      });
      ctx.strokeStyle = cssv("--data-1", "#33BBEE"); ctx.lineWidth = 1.2; ctx.stroke();
      ctx.lineTo(W - 1, H); ctx.lineTo(1, H); ctx.closePath();
      ctx.globalAlpha = 0.12; ctx.fillStyle = cssv("--data-1", "#33BBEE"); ctx.fill(); ctx.globalAlpha = 1;
    }
  }

  // N18：顶栏全局搜索（KPI / 分区 / 指标键 / 进程 / 节点）
  const SEC_LIST = [
    ["总览", "sec-overview"], ["单机详情", "sec-detail"], ["进程下钻", "sec-drill"],
    ["归因堆叠", "sec-attribution"], ["进程", "sec-processes"], ["能力清单", "sec-capabilities"],
    ["Agent 快照", "sec-agent"], ["多机", "sec-nodes"], ["历史", "sec-history"],
    ["会话", "sec-sessions"], ["面板编辑", "sec-editor"],
  ];
  function runSearch() {
    const box = $("#global-search"), res = $("#search-results");
    const qq = (box.value || "").trim().toLowerCase();
    if (!qq) { res.hidden = true; return; }
    const items = [];
    const push = (label, sub, sec, key) => {
      if ((label + " " + (sub || "")).toLowerCase().includes(qq)) items.push({ label, sub, sec, key });
    };
    for (const c of CARDS) push(c.el.slice(5), c.key, "sec-overview", c.key.startsWith("__") ? "" : c.key);
    for (const [label, sec] of SEC_LIST) push(label, "分区", sec);
    for (const e of state.caps.values()) if (e.support === "supported") push(e.metricKey, e.source, "sec-history", e.metricKey);
    for (const p of (state.procList || []).slice(0, 30)) push(p.name, "pid " + p.pid, "sec-processes");
    for (const n of (state.nodeList || [])) push(n.nodeId, n.origin, "sec-nodes");
    const top = items.slice(0, 12);
    res.innerHTML = top.length ? top.map((it, i) => `<div class="sr-item" data-i="${i}"><b>${it.label}</b><span>${it.sub || ""}</span></div>`).join("")
      : `<div class="sr-item"><b>无匹配</b><span>指标 / 进程 / 节点 / 分区</span></div>`;
    res.hidden = false;
    res._items = top;
  }
  function wireSearch() {
    const box = $("#global-search"), res = $("#search-results");
    if (!box) return;
    box.addEventListener("input", runSearch);
    box.addEventListener("keydown", (e) => { if (e.key === "Escape") res.hidden = true; });
    res.addEventListener("click", (e) => {
      const d = e.target.closest(".sr-item");
      if (!d || !res._items) return;
      const it = res._items[+d.dataset.i];
      if (!it) return;
      res.hidden = true;
      const sec = $("#" + it.sec);
      if (sec) sec.scrollIntoView({ behavior: "smooth", block: "start" });
      if (it.key) {
        const hk = $("#hist-key");
        if (hk && ![...hk.options].some((o) => o.value === it.key)) hk.add(new Option(it.key, it.key));
        if (hk) { hk.value = it.key; loadHistory(); }
      }
    });
    document.addEventListener("click", (e) => { if (!e.target.closest("#search-wrap")) res.hidden = true; });
  }

  // ── B.7 单机详情页（四分区；与总览同数据源，缺失如实标） ──
  function detailKeySets() {
    const caps = Array.from(state.caps.values()).filter((e) => e.support === "supported").map((e) => e.metricKey);
    const gpus = [...new Set(caps.filter((k) => /^gpu\.\d+\./.test(k)).map((k) => +k.match(/^gpu\.(\d+)\./)[1]))].sort((a, b) => a - b);
    return {
      fan: caps.find((k) => /^cooling\.fan/.test(k)),
      diskR: caps.find((k) => /^disk\..+\.read\.bps$/.test(k)),
      diskW: caps.find((k) => /^disk\..+\.write\.bps$/.test(k)),
      netR: caps.find((k) => /^net\..+\.rx\.bps$/.test(k)),
      netT: caps.find((k) => /^net\..+\.tx\.bps$/.test(k)),
      cores: caps.filter((k) => /^cpu\.core\d+\.util$/.test(k)).sort((a, b) => +a.match(/(\d+)/)[1] - +b.match(/(\d+)/)[1]),
      gpus,
      throttle: caps.filter((k) => /throttl/.test(k)),
    };
  }
  function drawBars(cv, pairs, unit) {
    if (!cv) return;
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const W = cv.clientWidth || 600, H = cv.clientHeight || 180;
    cv.width = W * dpr; cv.height = H * dpr;
    const ctx = cv.getContext("2d"); ctx.scale(dpr, dpr); ctx.clearRect(0, 0, W, H);
    if (!pairs.length) {
      ctx.fillStyle = cssv("--text-disabled", "#525B6E");
      ctx.fillText("无 supported 键（如实）", 8, H / 2); return;
    }
    const bw = Math.min(46, (W - 40) / pairs.length);
    pairs.forEach((p, i) => {
      const v = p.v == null ? 0 : p.v;
      const h = Math.max(2, (H - 34) * Math.min(1, v / (p.max || 100)));
      const x = 24 + i * bw;
      ctx.fillStyle = v >= (p.danger || 95) ? cssv("--status-danger", "#F5222D")
        : v >= (p.warn || 85) ? cssv("--status-warn", "#FAAD14") : cssv("--data-1", "#33BBEE");
      ctx.fillRect(x, H - 22 - h, bw - 6, h);
      ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
      ctx.font = "10px ui-monospace, monospace";
      ctx.fillText(p.label, x, H - 10);
      ctx.fillText(v.toFixed(0), x, H - 24 - h);
    });
    ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
    ctx.fillText(unit || "", 8, 12);
  }
  function loadDetail() {
    const dk = detailKeySets();
    const fk = dk.fan;
    drawChart($("#detail-power"), [
      { key: "power.cpu.package", color: cssv("--data-1", "#33BBEE"), label: "CPU W" },
      { key: "power.gpu.0.watts", color: cssv("--data-5", "#44AA99"), label: "GPU W" },
      ...(fk ? [{ key: fk, color: cssv("--data-3", "#9944F9"), label: "Fan RPM", axis: "r", unit: "RPM" }] : []),
    ], "W", 65, 90);
    const cpuT = state.cpuTempKeys[0] || "cooling.cpu.temp_c";
    const gpuT = state.gpuTempKeys[0] || "gpu.0.temp_c";
    drawChart($("#detail-temp"), [
      { key: cpuT, color: cssv("--data-2", "#0077BB"), label: "CPU °C" },
      { key: gpuT, color: cssv("--data-error", "#EE6677"), label: "GPU °C" },
    ], "C", 75, 90);
    drawBars($("#detail-cores"), dk.cores.map((k, i) => ({ label: "c" + i, v: lastVal(k), max: 100 })), "core util %");
    const mt = lastVal("memory.total.bytes"), mu = lastVal("memory.used.bytes");
    drawBars($("#detail-memstack"), mu == null ? [] : [
      { label: "used", v: mu / 2 ** 30, max: (mt || mu * 2) / 2 ** 30, warn: 1e9 },
      { label: "free", v: Math.max(0, ((mt || 0) - (mu || 0)) / 2 ** 30), max: (mt || mu * 2) / 2 ** 30 },
    ], "GB");
    drawChart($("#detail-disk"), [
      ...(dk.diskR ? [{ key: dk.diskR, color: cssv("--data-1", "#33BBEE"), label: "Read" }] : []),
      ...(dk.diskW ? [{ key: dk.diskW, color: cssv("--data-4", "#AA4499"), label: "Write" }] : []),
    ], "bps");
    drawChart($("#detail-net"), [
      ...(dk.netR ? [{ key: dk.netR, color: cssv("--data-2", "#0077BB"), label: "Rx" }] : []),
      ...(dk.netT ? [{ key: dk.netT, color: cssv("--data-5", "#44AA99"), label: "Tx" }] : []),
    ], "bps");
    const gbox = $("#detail-gpu");
    gbox.innerHTML = dk.gpus.length ? dk.gpus.map((g) => {
      const u = lastVal(`gpu.${g}.util`), vt = lastVal(`gpu.${g}.vram.bytes`), tc = lastVal(`gpu.${g}.temp_c`), pw = lastVal(`power.gpu.${g}.watts`);
      return `<div class="gpu-card"><b>GPU ${g}</b>
        <span>util <i>${u == null ? "—" : u.toFixed(1) + "%"}</i></span>
        <span>vram <i>${vt == null ? "—" : fmtBytes(vt)}</i></span>
        <span>temp <i>${tc == null ? "—" : tc.toFixed(1) + "°C"}</i></span>
        <span>power <i>${pw == null ? "—" : pw.toFixed(1) + "W"}</i></span></div>`;
    }).join("") : `<span class="empty">无 GPU（如实）</span>`;
    $("#detail-fan").textContent = fk ? (lastVal(fk) == null ? "—" : lastVal(fk).toFixed(0) + " RPM") + " · " + fk : "—（无风扇传感器）";
    $("#detail-throttle").textContent = dk.throttle.length ? dk.throttle.map((k) => k + "=" + (lastVal(k) ?? "—")).join(" ") : "—（无节流事件源）";
    const dtp = $("#detail-proc-table tbody");
    if (dtp) {
      const list = (state.procList || []).slice(0, 10);
      dtp.innerHTML = list.length ? list.map((p) => `<tr><td class="num-col" style="text-align:left">${p.pid}</td><td>${p.name}</td><td class="num-col">${p.cpuPercent.toFixed(1)}%</td><td class="num-col">${fmtBytes(p.memRssBytes)}</td></tr>`).join("")
        : `<tr><td colspan="4" class="empty">—</td></tr>`;
    }
    $("#detail-node").textContent = ($("#node-badge") || {}).textContent || "—";
  }

  // ── B.7 进程下钻（左进程树 | 右该进程指标 + 贡献占比 + 日志流） ──
  let drillPid = null;
  function loadDrillTree() {
    const box = $("#drill-tree");
    const list = state.procList || [];
    if (!box) return;
    if (!list.length) { box.innerHTML = `<span class="empty">加载中…</span>`; return; }
    const pidSet = new Set(list.map((p) => p.pid));
    const kids = new Map();
    for (const p of list) {
      if (p.ppid && pidSet.has(p.ppid)) { const a = kids.get(p.ppid) || []; a.push(p); kids.set(p.ppid, a); }
    }
    const roots = list.filter((p) => !p.ppid || !pidSet.has(p.ppid)).sort((a, b) => b.cpuPercent - a.cpuPercent);
    let html = "";
    const walk = (p, depth) => {
      html += `<div class="drill-node${drillPid === p.pid ? " sel" : ""}" data-pid="${p.pid}" style="padding-left:${depth * 12}px">${p.name}<span class="num-col">${p.cpuPercent.toFixed(1)}%</span></div>`;
      for (const k of (kids.get(p.pid) || []).sort((a, b) => b.cpuPercent - a.cpuPercent)) walk(k, depth + 1);
    };
    roots.slice(0, 40).forEach((p) => walk(p, 0));
    box.innerHTML = html;
  }
  function drillSelect(pid) {
    drillPid = pid;
    const p = (state.procList || []).find((x) => x.pid === pid);
    $("#drill-pick").textContent = p ? `${p.pid} ${p.name}` : String(pid);
    $("#drill-metric-note").textContent = p ? `CPU ${p.cpuPercent.toFixed(1)}% · RSS ${fmtBytes(p.memRssBytes)} · 线程 ${p.threads || 0}` : "—";
    loadDrillTree();
    const now = Date.now();
    api("/api/v1/process-history?key=process.cpu.util&from=" + (now - 300000) + "&to=" + now + "&step=2000&limit=20")
      .then((res) => {
        const series = res.series || [];
        const mine = series.find((s) => s.pid === pid);
        drawProcLine($("#drill-chart"), mine);
        const total = series.reduce((s, x) => s + (x.latest || 0), 0) || 1;
        $("#drill-contrib").textContent = mine
          ? `贡献 ${(mine.latest / total * 100).toFixed(1)}% · 最新 ${mine.latest.toFixed(1)}%（Top ${series.length} 归因序列）`
          : `不在 Top ${series.length} 归因序列（如实）`;
        renderDrillLog(mine, p);
      }).catch(() => {});
  }
  function drawProcLine(cv, s) {
    if (!cv) return;
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const W = cv.clientWidth || 600, H = cv.clientHeight || 200;
    cv.width = W * dpr; cv.height = H * dpr;
    const ctx = cv.getContext("2d"); ctx.scale(dpr, dpr); ctx.clearRect(0, 0, W, H);
    const pts = (s && s.points) || [];
    if (pts.length < 2) {
      ctx.fillStyle = cssv("--text-disabled", "#525B6E");
      ctx.fillText("该进程无归因历史（等待采集）", 8, H / 2); return;
    }
    const padL = 40, padB = 18, padT = 16, padR = 8;
    const t0 = pts[0].ts, span = Math.max(pts[pts.length - 1].ts - t0, 1);
    let lo = 0, hi = Math.max(...pts.map((p) => p.avg)) * 1.2 || 1;
    ctx.strokeStyle = cssv("--border-subtle", "#242C3D"); ctx.lineWidth = 1;
    ctx.font = "11px ui-monospace, monospace"; ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
    for (let i = 0; i <= 3; i++) {
      const y = padT + (H - padT - padB) * i / 3;
      ctx.beginPath(); ctx.moveTo(padL, y); ctx.lineTo(W - padR, y); ctx.stroke();
      ctx.fillText((hi - (hi - lo) * i / 3).toFixed(1), 4, y + 4);
    }
    ctx.strokeStyle = cssv("--data-1", "#33BBEE"); ctx.lineWidth = 2; ctx.beginPath();
    pts.forEach((p, i) => {
      const x = padL + (W - padL - padR) * (p.ts - t0) / span;
      const y = padT + (H - padT - padB) * (hi - p.avg) / (hi - lo);
      i ? ctx.lineTo(x, y) : ctx.moveTo(x, y);
    });
    ctx.stroke();
    ctx.fillText("process.cpu.util %", padL, H - 5);
  }
  function renderDrillLog(mine, p) {
    const box = $("#drill-log");
    if (!box) return;
    const pts = (mine && mine.points) || [];
    const lines = pts.slice(-24).map((q) => {
      const t = new Date(q.ts).toLocaleTimeString("zh-CN", { hour12: false });
      return `<span>${t} pid=${p ? p.pid : "?"} cpu=${q.avg.toFixed(1)}%${mine && mine.estimate ? "（估算）" : ""}</span>`;
    });
    box.innerHTML = (lines.length ? lines : [`<span>无日志流（合成自归因历史，如实）</span>`]).join("");
    box.scrollTop = box.scrollHeight;
  }

  // ── B.7 多机卡片网格 + 侧滑面板（384px） ──
  function renderNodeCards(nodes, self) {
    const box = $("#node-cards");
    if (!box) return;
    box.innerHTML = nodes.length ? nodes.map((n) => `<div class="node-card" data-node="${n.nodeId}" tabindex="0">
      <div class="nc-head"><b>${n.nodeId}${n.nodeId === self ? " ★" : ""}</b>
        <span style="color:${ORIGIN_COL[n.origin] || "var(--text-secondary)"}">● ${n.origin}</span></div>
      <div class="nc-grid"><span>CPU</span><b>${n.cpuUtil == null ? "—" : n.cpuUtil.toFixed(1) + "%"}</b>
        <span>内存</span><b>${n.memUsedPercent == null ? "—" : n.memUsedPercent.toFixed(1) + "%"}</b>
        <span>CPU温</span><b>${n.cpuTemp == null ? "—" : n.cpuTemp.toFixed(1) + "°C"}</b>
        <span>告警</span><b>${n.alerts == null ? "?" : n.alerts}</b></div>
      <div class="nc-top">Top: ${n.topProcess || "—"} · 进程 ${n.processCount}</div></div>`).join("")
      : `<span class="empty">无节点（汇总未启用时用「添加」手动接一台）</span>`;
  }
  function openDrawer(n) {
    const d = $("#node-drawer");
    d.hidden = false;
    d.innerHTML = `<div class="nd-head"><b>${n.nodeId}</b><button class="btn btn-xs" id="nd-close" aria-label="关闭">×</button></div>
      <div class="nd-body">
        <div class="nd-row"><span>来源</span><b>${n.origin}</b></div>
        <div class="nd-row"><span>平台</span><b>${n.platform || "—"}</b></div>
        <div class="nd-row"><span>CPU</span><b>${n.cpuUtil == null ? "—" : n.cpuUtil.toFixed(1) + "%"}</b></div>
        <div class="nd-row"><span>内存</span><b>${n.memUsedPercent == null ? "—" : n.memUsedPercent.toFixed(1) + "%"}</b></div>
        <div class="nd-row"><span>Top 进程</span><b>${n.topProcess || "—"}</b></div>
        <div class="nd-row"><span>地址</span><b>${n.url || "—"}</b></div>
        <canvas id="nd-chart" height="140"></canvas>
        <div id="nd-note" class="nd-note">—</div>
      </div>`;
    $("#nd-close").addEventListener("click", () => { d.hidden = true; });
    const now = Date.now();
    api("/api/v1/history?node=" + encodeURIComponent(n.nodeId) + "&keys=cpu.total.util&from=" + (now - 300000) + "&to=" + now + "&step=5000")
      .then((res) => {
        const pts = (res.series || {})["cpu.total.util"] || [];
        $("#nd-note").textContent = pts.length
          ? `node=${n.nodeId} · ${pts.length} 点 · source=${Object.values(res.source || {}).join(",")}`
          : "该节点无历史（仅汇总字段，如实）";
        drawProcLine($("#nd-chart"), pts.length ? { points: pts.map((p) => ({ ts: p.ts, avg: p.avg })), estimate: false } : null);
      }).catch(() => { $("#nd-note").textContent = "历史查询失败"; });
  }
  async function loadSessions() {
    try {
      const res = await api("/api/v1/sessions");
      const list = res.sessions || [];
      $("#sess-summary").textContent = res.enabled === false
        ? "录制未开启（-record=false）"
        : `录制中 ${list.length} 个会话` + (res.retention
          ? `（保留 ${res.retention.keepDays > 0 ? res.retention.keepDays + " 天" : "不按天"}${res.retention.maxKeep > 0 ? " / 最新 " + res.retention.maxKeep + " 个" : ""}）`
          : "");
      const rows = list.map((s) => `<tr><td>${s.sid}${s.active ? " ★" : ""}</td>
        <td>${s.active ? "录制中" : "已存档"}</td>
        <td>${s.node || "—"}</td><td>${s.platform || "—"}</td>
        <td>${s.start ? new Date(s.start).toLocaleTimeString("zh-CN", { hour12: false }) : "—"}</td>
        <td class="num-col">${s.samples}</td>
        <td class="num-col">${s.procs}</td>
        <td class="num-col">${fmtBytes(s.bytes)}</td>
        <td><a class="btn btn-xs" target="_blank" href="/api/v1/sessions/replay?token=${encodeURIComponent(token)}&id=${s.sid}">回放 JSON</a></td>
        <td class="num-col"><button class="btn btn-xs" data-del="${s.sid}">删</button></td></tr>`);
      $("#sess-table tbody").innerHTML = rows.length ? rows.join("")
        : `<tr><td colspan="10" class="empty">无会话（-record 未开启）</td></tr>`;
      $("#sess-table").querySelectorAll("[data-del]").forEach((b) =>
        b.addEventListener("click", () => apiDel("/api/v1/sessions?id=" + encodeURIComponent(b.dataset.del))
          .then(loadSessions)));
    } catch { /* 断连保留旧表 */ }
  }

  // ── 进程归因堆叠面积图（2.2 / §6.11：真实历史，非快照分带） ──
  const DATA_VARS = ["--data-1", "--data-2", "--data-3", "--data-4", "--data-5", "--data-6", "--data-7", "--data-8"];
  async function loadAttribution() {
    const key = $("#attr-key").value;
    const now = Date.now();
    try {
      const res = await api("/api/v1/process-history?key=" + encodeURIComponent(key)
        + "&from=" + (now - state.rangeMs) + "&to=" + now + "&step=2000&limit=8");
      state.attrSeries = res.series || [];
      state.attrKey = key;
      $("#attr-estimate").hidden = !res.estimate;
      $("#attr-note").textContent = res.series && res.series.length
        ? `Top ${res.series.length} 进程 · 真实历史 · step 2s`
        : "该键暂无归因历史（等待采集）";
      drawStacked();
    } catch { /* 断连保留旧图 */ }
  }
  function drawStacked() {
    const canvas = $("#chart-stack");
    if (!canvas) return;
    const series = state.attrSeries || [];
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const W = canvas.clientWidth || 900, H = 260;
    canvas.width = W * dpr; canvas.height = H * dpr;
    const ctx = canvas.getContext("2d");
    ctx.scale(dpr, dpr);
    ctx.clearRect(0, 0, W, H);
    const padL = 52, padB = 22, padT = 26, padR = 150;
    // 统一时间轴（B.5）
    let t0 = Infinity, t1 = -Infinity, maxStack = 0;
    const cols = series.map((_, i) => cssv(DATA_VARS[i % DATA_VARS.length], "#33BBEE"));
    for (const s of series) for (const p of s.points) { if (p.ts < t0) t0 = p.ts; if (p.ts > t1) t1 = p.ts; }
    if (!isFinite(t0)) {
      ctx.fillStyle = cssv("--text-disabled", "#525B6E");
      ctx.fillText("暂无数据（等待采集或选其它归因键）", padL + 8, H / 2);
      return;
    }
    // 逐时间桶堆叠
    const buckets = new Map();
    for (let i = 0; i < series.length; i++) {
      for (const p of series[i].points) {
        let b = buckets.get(p.ts);
        if (!b) { b = new Array(series.length).fill(0); buckets.set(p.ts, b); }
        b[i] = p.avg;
      }
    }
    const sortedTs = Array.from(buckets.keys()).sort((a, b) => a - b);
    for (const ts of sortedTs) {
      let sum = 0;
      for (const v of buckets.get(ts)) sum += v;
      if (sum > maxStack) maxStack = sum;
    }
    if (maxStack <= 0) maxStack = 1;
    const span = Math.max(t1 - t0, 1);
    // 网格 + Y 轴
    ctx.strokeStyle = cssv("--border-subtle", "#242C3D"); ctx.lineWidth = 1;
    ctx.font = "12px ui-monospace, Menlo, Consolas, monospace";
    ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
    const fmtY = (v) => v >= 1e9 ? (v / 1e9).toFixed(1) + "G" : v >= 1e6 ? (v / 1e6).toFixed(0) + "M" : v >= 1e3 ? (v / 1e3).toFixed(0) + "k" : v.toFixed(1);
    for (let i = 0; i <= 4; i++) {
      const y = padT + (H - padT - padB) * i / 4;
      ctx.beginPath(); ctx.moveTo(padL, y); ctx.lineTo(W - padR, y); ctx.stroke();
      ctx.fillText(fmtY(maxStack * (1 - i / 4)), 4, y + 4);
    }
    // 堆叠面积（自下而上累积）：同一时间桶内按系列顺序累加，
    // 第 i 条的底边 = 前 i-1 条之和的顶边（不是各自独立累积，否则画成斜带）。
    const x = (ts) => padL + (W - padL - padR) * (ts - t0) / span;
    const y = (v) => padT + (H - padT - padB) * (1 - v / maxStack);
    for (let i = 0; i < series.length; i++) {
      const top = [], bottom = [];
      for (const ts of sortedTs) {
        const v = buckets.get(ts)[i];
        let base = 0;
        for (let k = 0; k < i; k++) base += buckets.get(ts)[k];
        bottom.push([x(ts), y(base)]);
        top.push([x(ts), y(base + v)]);
      }
      ctx.fillStyle = cols[i];
      ctx.globalAlpha = 0.85;
      ctx.beginPath();
      top.forEach((p, k) => (k ? ctx.lineTo(p[0], p[1]) : ctx.moveTo(p[0], p[1])));
      for (let k = bottom.length - 1; k >= 0; k--) ctx.lineTo(bottom[k][0], bottom[k][1]);
      ctx.closePath(); ctx.fill();
      ctx.globalAlpha = 1;
      ctx.strokeStyle = cols[i]; ctx.lineWidth = 1;
      ctx.beginPath();
      top.forEach((p, k) => (k ? ctx.lineTo(p[0], p[1]) : ctx.moveTo(p[0], p[1])));
      ctx.stroke();
    }
    // 图例：进程名 + 最新占比（2.2「显示占比」）
    let lx = W - padR + 10, ly = padT;
    ctx.font = "11px ui-monospace, Menlo, Consolas, monospace";
    const total = series.reduce((s, x2) => s + x2.latest, 0) || 1;
    for (let i = 0; i < series.length; i++) {
      const s = series[i];
      ctx.fillStyle = cols[i]; ctx.fillRect(lx, ly - 8, 9, 9);
      ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
      const pct = (s.latest / total * 100).toFixed(1);
      ctx.fillText(`${s.name || s.pid} ${fmtY(s.latest)} ${pct}%`, lx + 13, ly);
      ly += 15;
    }
    ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
    ctx.fillText(state.attrKey || "", padL, H - 6);
  }

  // ── Agent 快照（L.3） ──
  async function loadAgentSnapshot() {
    try {
      const res = await api("/api/v1/agent/snapshot?scope=all&compact=1&maxItems=20");
      $("#agent-link").href = "/api/v1/agent/snapshot?token=" + encodeURIComponent(token) + "&scope=all&compact=1";
      $("#agent-pre").textContent = JSON.stringify(res, null, 2).slice(0, 6000);
    } catch { /* ignore */ }
  }

  // ── 交互 ──
  $("#range-seg").addEventListener("click", (ev) => {
    const b = ev.target.closest("button");
    if (!b) return;
    $$("#range-seg button").forEach((x) => x.classList.remove("active"));
    b.classList.add("active");
    state.rangeMs = Number(b.dataset.range);
    renderAll();
    loadAttribution(); // 归因图与曲线共用时间范围（B.5 统一时间轴）
  });
  $("#btn-bigscreen").addEventListener("click", () => document.body.classList.toggle("bigscreen"));
  // 大屏深链（?bigscreen=1）：FX-16/17 与验收截图用
  if (params.get("bigscreen")) document.body.classList.add("bigscreen");
  // FX-17（F.3）：屏保式缓慢平移——大屏模式 + cinematic + 空闲 5min → 整屏 ≤2px/s 极缓平移；
  // 任意交互立即停止。含嵌入组件（iframe）时自动禁用（SRS F.3：避免 iframe 内容被移动导致误点）。
  fx.idleAt = Date.now();
  fx.panStop = () => {
    const sh = document.querySelector(".shell");
    if (sh && sh.style.transform) sh.style.transform = "";
  };
  for (const ev of ["pointerdown", "pointermove", "keydown", "wheel", "touchstart"]) {
    window.addEventListener(ev, () => { fx.idleAt = Date.now(); fx.panStop(); }, { passive: true });
  }
  setInterval(() => {
    if (!document.body.classList.contains("bigscreen") || !fxOn("FX-17")
      || document.querySelector("main iframe")) { fx.panStop(); return; }
    if (Date.now() - fx.idleAt < 300000) { fx.panStop(); return; }
    const sh = document.querySelector(".shell");
    if (!sh) return;
    const t = Date.now() / 1000;
    // 振幅 8/6px、周期 47/71s → 最大速度 ≈1.1px/s（≤2px/s 达标）
    const dx = 8 * Math.sin(t / 47 * Math.PI * 2);
    const dy = 6 * Math.cos(t / 71 * Math.PI * 2);
    sh.style.transform = `translate3d(${dx.toFixed(1)}px, ${dy.toFixed(1)}px, 0)`;
  }, 500);
  // F.4 FX 档位循环：off → subtle → cinematic（overrides 见 localStorage pulse_fx_overrides）
  $("#btn-fx").addEventListener("click", () => {
    const order = ["off", "subtle", "cinematic"];
    fx.level = order[(order.indexOf(fx.level) + 1) % 3];
    localStorage.setItem("pulse_fx", fx.level);
    fxApply();
  });
  fx.level = params.get("fx") || localStorage.getItem("pulse_fx") || "off";
  fxApply();
  $("#attr-key").addEventListener("change", loadAttribution);
  $("#proc-sort").addEventListener("change", loadProcs);
  $("#node-add").addEventListener("click", () => {
    const url = $("#node-url").value.trim();
    if (!url) return;
    apiPost("/api/v1/nodes", { url, nodeId: $("#node-id").value.trim(),
      token: $("#node-token").value.trim() })
      .then(() => { $("#node-url").value = ""; $("#node-token").value = ""; loadNodes(); });
  });
  $("#hist-go").addEventListener("click", loadHistory);
  $("#hist-key").addEventListener("change", loadHistory);
  const hn = $("#hist-node");
  if (hn) hn.addEventListener("change", loadHistory);
  $("#hist-range").addEventListener("change", loadHistory);
  $("#sess-new").addEventListener("click", () => apiPost("/api/v1/sessions", {}).then(loadSessions));
  // 只读分享链接（2.4：带过期时间；默认 1h，复制进剪贴板）
  $("#btn-share").addEventListener("click", async () => {
    try {
      const r = await apiPost("/api/v1/auth", { ttlS: 3600 });
      const link = location.origin + "/?token=" + r.token;
      const exp = new Date(r.expiresAt).toLocaleTimeString("zh-CN", { hour12: false });
      try { await navigator.clipboard.writeText(link); $("#btn-share").textContent = "已复制 ✓"; }
      catch { prompt("只读分享链接（" + exp + " 过期）：", link); }
      setTimeout(() => { $("#btn-share").textContent = "分享"; }, 2000);
    } catch { $("#btn-share").textContent = "失败"; setTimeout(() => { $("#btn-share").textContent = "分享"; }, 2000); }
  });

  // ── 主题：亮色为默认基线，暗色次优先（localStorage + 系统偏好初始化） ──
  const cssv = (n, fb) => getComputedStyle(document.documentElement).getPropertyValue(n).trim() || fb;
  function applyTheme(t) {
    document.documentElement.dataset.theme = t;
    localStorage.setItem("pulse_theme", t);
    $("#btn-theme").textContent = t === "light" ? "暗色" : "亮色";
    renderAll(); // 图表取色随主题刷新
    drawStacked();
  }
  applyTheme(params.get("theme") || localStorage.getItem("pulse_theme") ||
    (matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light"));
  $("#btn-theme").addEventListener("click", () =>
    applyTheme(document.documentElement.dataset.theme === "light" ? "dark" : "light"));
  $("#token-go").addEventListener("click", () => {
    token = $("#token-input").value.trim();
    if (token) { localStorage.setItem("pulse_token", token); location.reload(); }
  });
  $$(".nav-item").forEach((a) => a.addEventListener("click", () => {
    $$(".nav-item").forEach((x) => x.classList.remove("active"));
    a.classList.add("active");
  }));

  // ── 启动 ──
  if (!token) {
    $("#token-box").hidden = false;
  }
  loadCaps().then(() => {
    if (token) connectWS();
    else {
      // 无 token：静态页可开，API 401 → 提示输入
      $("#node-status").textContent = "未提供 Token：右上角输入 pulsed 启动时打印的 Token";
    }
  });
  setInterval(loadProcs, 2000);
  loadProcs();
  setInterval(loadMetricsREST, 1000);
  loadMetricsREST();
  seedHistory();
  loadAlerts();
  setInterval(loadAlerts, 3000);
  loadCasts();
  setInterval(loadCasts, 2000);
  loadAttribution();
  setInterval(loadAttribution, 3000);
  loadNodes();
  setInterval(loadNodes, 5000);
  loadHistory();
  loadSessions();
  setInterval(loadSessions, 10000);

  // ── M9 启动 wiring：N10 单位偏好 / N13 虚拟滚动 / N14 / N18 搜索 / B.7 页面 ──
  const up = $("#units-pref");
  if (up) {
    up.value = unitsPref;
    up.addEventListener("change", () => {
      unitsPref = up.value; localStorage.setItem("pulse_units", unitsPref);
      renderAll(); loadProcs();
    });
  }
  const pw = $("#proc-wrap");
  if (pw) pw.addEventListener("scroll", renderProcWindow);
  const nb = $("#btn-contrast");
  if (nb) nb.addEventListener("click", () => applyContrast(document.documentElement.dataset.contrast !== "high"));
  applyContrast(localStorage.getItem("pulse_contrast") === "1");
  wireSearch();
  const nc = $("#node-cards");
  if (nc) nc.addEventListener("click", (e) => {
    const c = e.target.closest(".node-card");
    if (c) openDrawer((state.nodeList || []).find((n) => n.nodeId === c.dataset.node) || { nodeId: c.dataset.node });
  });
  const dt = $("#drill-tree");
  if (dt) dt.addEventListener("click", (e) => {
    const d = e.target.closest(".drill-node");
    if (d) drillSelect(+d.dataset.pid);
  });
  setInterval(loadDetail, 2000); loadDetail();
  setInterval(loadDrillTree, 3000); loadDrillTree();
  ariaPass();
  // 截图/演示 URL 参数：bartexture（J.7 全局纹理）/ contrast（N14）/ drill（下钻选中）/ drawer（侧滑）
  const btq = params.get("bartexture");
  if (btq) localStorage.setItem("pulse_bartexture", JSON.stringify({ preset: btq, intensity: 0.8, speed: 1 }));
  if (params.get("contrast")) { localStorage.setItem("pulse_contrast", "1"); applyContrast(true); }
  const dq = params.get("drill");
  if (dq) setTimeout(() => drillSelect(+dq), 1600);
  const sc = params.get("scroll");
  if (sc) setTimeout(() => { const el = $("#" + sc); if (el) el.scrollIntoView(); }, 900);
  if (params.get("top")) document.body.style.marginTop = (-Number(params.get("top"))) + "px";
  const drw = params.get("drawer");
  if (drw) setTimeout(() => openDrawer((state.nodeList || []).find((n) => n.nodeId === drw) || { nodeId: drw }), 1600);

  // ── M10 本地壳通道（SRS H.6 / I.6 postMessage 联动；SRS-CHECK「postMessage ❌」→ M10） ──
  // Windows WebView2：window.chrome.webview.postMessage + 'message' 事件（壳→web 走 PostWebMessageAsJson）。
  // Linux WebKitGTK：window.webkit.messageHandlers.pulse.postMessage；壳→web 走 window.pulseShellCommand(obj)。
  // 浏览器降级（H.6 同口径）：无通道 → shell-strip 显示「浏览器降级」，壳用默认浏览器 + 快照链。
  // 通道定义（双向，docs/m10.md）：
  //   壳→web：{cmd:"shell.view",template,layout,theme,fx,bigscreen} / {cmd:"shell.vis",visible} / {cmd:"shell.fx",level}
  //   web→壳：{cmd:"shell.hello",view,ua} / {cmd:"shell.status",view,fps,degraded} / {cmd:"shell.ack",template,applied} / {cmd:"shell.vis.ack",visible}
  (function shellChannel() {
    const strip = $("#shell-strip");
    const wv2 = window.chrome && window.chrome.webview;
    const wk = window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.pulse;
    let post = null;
    function curView() {
      return {
        template: params.get("shell-template") || "-",
        layout: window.PP && PP.shellView ? PP.shellView.layoutName() : "",
        theme: document.documentElement.dataset.theme || "light",
        fx: fx.level,
        bigscreen: document.body.classList.contains("bigscreen"),
      };
    }
    function send(o) { if (post) { try { post(o); } catch { } } }
    function applyView(m) {
      if (m.theme === "light" || m.theme === "dark") applyTheme(m.theme);
      if (["off", "subtle", "cinematic"].includes(m.fx)) {
        fx.level = m.fx; localStorage.setItem("pulse_fx", m.fx); fxApply();
      }
      if (m.bigscreen !== undefined) document.body.classList.toggle("bigscreen", !!m.bigscreen);
      if (m.layout && window.PP && PP.shellView) {
        if (!PP.shellView.isEditing()) PP.shellView.editing(true);
        PP.shellView.load(m.layout);
      }
      if (m.template) params.set("shell-template", m.template);
    }
    function handle(m) {
      if (!m || typeof m !== "object") return;
      if (m.cmd === "shell.view") {
        applyView(m);
        send({ cmd: "shell.ack", template: m.template || "", applied: { theme: document.documentElement.dataset.theme, fx: fx.level, bigscreen: document.body.classList.contains("bigscreen"), layout: window.PP && PP.shellView ? PP.shellView.layoutName() : "" } });
      } else if (m.cmd === "shell.vis") {
        document.documentElement.classList.toggle("shell-hidden", !m.visible);
        send({ cmd: "shell.vis.ack", visible: !!m.visible });
      } else if (m.cmd === "shell.fx") {
        fx.level = m.level; localStorage.setItem("pulse_fx", m.level); fxApply();
      }
      updateStrip();
    }
    function updateStrip() {
      if (!strip) return;
      strip.hidden = false;
      const v = curView();
      strip.textContent = post
        ? "壳通道 ✓（" + (wv2 ? "WebView2" : "WebKitGTK") + "） · view=" + v.template + " · theme=" + v.theme + " · fx=" + fx.level + (fxPerf.degraded ? " · 降级" : "") + " · fps=" + Math.round(fxPerf.fps)
        : "壳通道：浏览器降级（H.6 降级链：webview→snapshot→link）";
    }
    if (wv2) { post = (o) => wv2.postMessage(o); wv2.addEventListener("message", (e) => handle(e.data)); }
    else if (wk) { post = (o) => wk.postMessage(JSON.stringify(o)); window.pulseShellCommand = (j) => handle(typeof j === "string" ? JSON.parse(j) : j); }
    if (strip) {
      updateStrip();
      if (post) {
        // web→壳：启动回报 hello；每 2s 回报 status（view/fps/降级态）——壳侧护栏与标题用（I.9 性能护栏）
        send({ cmd: "shell.hello", view: curView(), ua: navigator.userAgent.slice(0, 48) });
        setInterval(() => { send({ cmd: "shell.status", view: curView(), fps: Math.round(fxPerf.fps), degraded: fxPerf.degraded }); updateStrip(); }, 2000);
      }
    }
  })();

  // editor.js（M4）共享：缓冲区 / Token 取色 / REST / 字节格式化；M10：fxPerf（壳护栏）/ shellView（editor.js 注入）
  window.PP = { state, cssv, api, fmtBytes, getToken: () => token, fxOn, fxSpring, fxToast,
    fxState, barCfg, layoutFlair, setLayoutFlair: (f) => { flairSrc = f || null; }, fxPerf };
})();
