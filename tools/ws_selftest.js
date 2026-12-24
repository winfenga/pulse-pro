// tools/ws_selftest.js — WS 自检（零依赖）：
//   subscribe(单键) → samples 按订阅过滤 → unsubscribe → 静默 + unsubscribed ack → subscribe(空) → 全订阅。
// 用法：node ws_selftest.js [port] [token]（默认 8420 demo1234）
const net = require("net");
const crypto = require("crypto");
const port = +(process.argv[2] || 8420);
const token = process.argv[3] || "demo1234";
const ONE = "cpu.total.util";

const s = net.connect(port, "127.0.0.1", () => {
  s.write("GET /ws/v1/stream?token=" + encodeURIComponent(token) + " HTTP/1.1\r\n" +
    "Host: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
    "Sec-WebSocket-Key: " + crypto.randomBytes(16).toString("base64") + "\r\n" +
    "Sec-WebSocket-Version: 13\r\n\r\n");
});

let stage = 1; // 1 单键订阅  2 退订后  3 空订阅=全部
const cnt = [0, 0, 0, 0];
const keysSeen = [new Set(), new Set(), new Set(), new Set()];
let unsubAck = false, hello = false;
let buf = Buffer.alloc(0);
let hdrDone = false; // 先吃掉 HTTP 101 握手响应头，再按帧解析

function textFrame(payload) {
  const b = Buffer.from(payload);
  const m = crypto.randomBytes(4);
  const body = Buffer.from(b);
  for (let i = 0; i < body.length; i++) body[i] ^= m[i % 4];
  return Buffer.concat([Buffer.from([0x81, 0x80 | b.length]), m, body]);
}

function handle(msg) {
  if (msg.type === "hello") {
    hello = true;
    s.write(textFrame(JSON.stringify({ type: "subscribe", keys: [ONE], intervalMs: 1000 })));
  } else if (msg.type === "samples") {
    cnt[stage] += msg.samples.length;
    for (const x of msg.samples) keysSeen[stage].add(x.metricKey);
  } else if (msg.type === "unsubscribed") {
    unsubAck = true;
  }
}

s.on("data", (d) => {
  buf = Buffer.concat([buf, d]);
  if (!hdrDone) {
    const idx = buf.indexOf("\r\n\r\n");
    if (idx === -1) return;
    buf = buf.slice(idx + 4);
    hdrDone = true;
  }
  while (buf.length >= 2) {
    const op = buf[0] & 0x0f;
    let len = buf[1] & 0x7f, off = 2;
    if (len === 126) { len = buf.readUInt16BE(2); off = 4; }
    else if (len === 127) { len = Number(buf.readBigUInt64BE(2)); off = 10; }
    if (buf.length < off + len) break;
    const payload = buf.slice(off, off + len);
    buf = buf.slice(off + len);
    if (op === 1) { try { handle(JSON.parse(payload.toString())); } catch (e) {} }
  }
});

const t0 = Date.now();
const iv = setInterval(() => {
  const el = Date.now() - t0;
  if (stage === 1 && el > 2600) { stage = 2; s.write(textFrame(JSON.stringify({ type: "unsubscribe" }))); }
  else if (stage === 2 && el > 5400) { stage = 3; s.write(textFrame(JSON.stringify({ type: "subscribe", keys: [] }))); }
  else if (stage === 3 && el > 8000) {
    clearInterval(iv);
    const single = keysSeen[1];
    // cnt[2] 允许 ≤1：退订帧在途时可能有一帧 samples 已到（竞态窗口 <1s）
    const ok = hello &&
      cnt[1] > 0 && single.size === 1 && single.has(ONE) &&
      cnt[2] <= 1 && unsubAck &&
      cnt[3] > 0 && keysSeen[3].size > 1;
    console.log(JSON.stringify({
      ok, hello, cnt,
      singleKeys: [...single],
      unsubAck,
      allKeysCount: keysSeen[3].size,
    }));
    console.log(ok ? "WS_OK" : "WS_FAIL");
    s.end();
    process.exit(ok ? 0 : 1);
  }
});
s.on("error", (e) => { console.log("WS_FAIL", e.message); process.exit(1); });
