// tools/ws_alert_check.js — 收 WS 帧，验证 G.1 的 alert 帧与 samples 帧（零依赖，Node ≥18 内置 WebSocket）。
// 用法：node tools/ws_alert_check.js [port] [token] [waitMs]
const port = process.argv[2] || "8422";
const token = process.argv[3] || "demo1234";
const waitMs = Number(process.argv[4] || 12000);
const url = `ws://127.0.0.1:${port}/ws/v1/stream?token=${encodeURIComponent(token)}`;
const ws = new WebSocket(url);
const seen = { hello: 0, samples: 0, alert: 0, other: 0 };
let lastAlert = null;
ws.onopen = () => ws.send(JSON.stringify({ type: "subscribe", keys: [], intervalMs: 1000 }));
ws.onmessage = (ev) => {
  let m;
  try { m = JSON.parse(ev.data); } catch { return; }
  seen[m.type] = (seen[m.type] || 0) + 1;
  if (m.type === "alert") lastAlert = m;
};
setTimeout(() => {
  const ok = seen.hello >= 1 && seen.samples >= 1 && seen.alert >= 1;
  console.log(JSON.stringify({ seen, alertSample: lastAlert && {
    ts: lastAlert.ts,
    n: (lastAlert.alerts || []).length,
    first: lastAlert.alerts && lastAlert.alerts[0] && {
      id: lastAlert.alerts[0].id, level: lastAlert.alerts[0].level,
      state: lastAlert.alerts[0].state, metricKey: lastAlert.alerts[0].metricKey,
      message: (lastAlert.alerts[0].message || "").slice(0, 80),
    },
  } }));
  console.log(ok ? "WS_ALERT_OK" : "WS_ALERT_FAIL");
  ws.close();
}, waitMs);