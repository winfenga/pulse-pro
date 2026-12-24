// Pulse Pro 前端骨架（SRS 4 章 / 附录 B；WS 协议 G.1；agent L.3）
(() => {
  "use strict";
  const $ = (s) => document.querySelector(s);
  const $$ = (s) => Array.from(document.querySelectorAll(s));

  const params = new URLSearchParams(location.search);
  let token = params.get("token") || localStorage.getItem("pulse_token") || "";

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

  function fmtBytes(b) {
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
    const W = canvas.clientWidth || 800, H = 320;
    canvas.width = W * dpr; canvas.height = H * dpr;
    const ctx = canvas.getContext("2d");
    ctx.scale(dpr, dpr);
    ctx.clearRect(0, 0, W, H);
    const padL = 44, padB = 20, padT = 26, padR = 10;
    const all = [];
    for (const s of series) all.push(...windowed(s.key));
    let lo = 0, hi = 100;
    if (all.length) {
      lo = Math.min(...all.map((p) => p.v)); hi = Math.max(...all.map((p) => p.v));
      if (hi - lo < 1e-6) hi = lo + 1;
      const pad = (hi - lo) * 0.15; lo -= pad; hi += pad;
      if (lo > 0 && warn == null) lo = 0;
    }
    // 网格（仅水平、1px 描边色，随主题）
    ctx.strokeStyle = cssv("--border-subtle", "#242C3D"); ctx.lineWidth = 1;
    ctx.font = "12px ui-monospace, Menlo, Consolas, monospace";
    ctx.fillStyle = cssv("--text-secondary", "#8A93A6");
    for (let i = 0; i <= 4; i++) {
      const y = padT + (H - padT - padB) * i / 4;
      ctx.beginPath(); ctx.moveTo(padL, y); ctx.lineTo(W - padR, y); ctx.stroke();
      const val = hi - (hi - lo) * i / 4;
      ctx.fillText(val.toFixed(val >= 100 ? 0 : 1), 4, y + 4);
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
          const y = padT + (H - padT - padB) * (hi - p.v) / (hi - lo);
          i === 0 ? ctx.moveTo(x, y) : ctx.lineTo(x, y);
        });
        ctx.stroke();
        if (fxOn("FX-10")) ctx.shadowBlur = 0;
        const lp = pts[pts.length - 1];
        const x = padL + (W - padL - padR) * (lp.ts - t0) / span;
        const y = padT + (H - padT - padB) * (hi - lp.v) / (hi - lo);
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
    // FX-11（F.3）：最新点 350ms 涟漪扩散；高频模式（≤100ms）自动禁用避免刷屏。
    // 按最新 ts 去重：同一数据帧只起一圈。
    if (fxOn("FX-11") && prog >= 1 && (state.wsIntervalMs || 1000) > 100 && fx11Pts.length) {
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

  // ── 进程表（2s 轮询；B.3 等宽右对齐） ──
  async function loadProcs() {
    try {
      const res = await api("/api/v1/processes");
      const sortKey = ($("#proc-sort") || {}).value || "cpuPercent";
      const val = (p) => sortKey === "ioTotal"
        ? ((p.ioReadBytes || 0) + (p.ioWriteBytes || 0)) : (p[sortKey] || 0);
      const list = (res.processes || []).slice().sort((a, b) => val(b) - val(a)).slice(0, 60);
      const rows = list.map((p) =>
        `<tr><td class="num-col" style="text-align:left">${p.pid}</td>
         <td>${p.name}</td>
         <td class="num-col">${p.cpuPercent.toFixed(1)}</td>
         <td class="num-col">${fmtBytes(p.memRssBytes)}</td>
         <td class="num-col">${p.memPssBytes ? fmtBytes(p.memPssBytes) : "—"}</td>
         <td class="num-col">${p.threads || 0}</td>
         <td class="num-col">${fmtBytes((p.ioReadBytes || 0) + (p.ioWriteBytes || 0))}</td>
         <td title="${(p.cmdline || "").replace(/"/g, "&quot;")}">${p.cmdline || ""}</td></tr>`);
      $("#proc-table tbody").innerHTML = rows.length ? rows.join("")
        : `<tr><td colspan="8" class="empty">无进程数据</td></tr>`;
    } catch { /* 断连时保留旧表 */ }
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
      if (t - fx.lastDraw < 33) return;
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
      if (!parts) parts = Array.from({ length: 120 }, () => ({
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
  loadAttribution();
  setInterval(loadAttribution, 3000);
  loadNodes();
  setInterval(loadNodes, 5000);
  loadHistory();
  loadSessions();
  setInterval(loadSessions, 10000);

  // editor.js（M4）共享：缓冲区 / Token 取色 / REST / 字节格式化
  window.PP = { state, cssv, api, fmtBytes, getToken: () => token, fxOn, fxSpring, fxToast };
})();
