// m12-hello-probe.js — M12 诊断（零依赖裸 net WS）：收 cast_hello/chunk/progress/end 打印结构。
// 用法：node tools/m12-hello-probe.js [port] [token] [waitMs]
const net = require("net");
const crypto = require("crypto");
const port = +(process.argv[2] || 8420);
const token = process.argv[3] || "demo1234";
const waitMs = Number(process.argv[4] || 3000);

const s = net.connect(port, "127.0.0.1", () => {
  s.write("GET /ws/v1/stream?token=" + encodeURIComponent(token) + " HTTP/1.1\r\n" +
    "Host: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
    "Sec-WebSocket-Key: " + crypto.randomBytes(16).toString("base64") + "\r\n" +
    "Sec-WebSocket-Version: 13\r\n\r\n");
});
let buf = Buffer.alloc(0);
let hdrDone = false;
let chunks = 0, prog = 0, hello = false, acked = false;

function send(payload) {
  const b = Buffer.from(payload);
  const m = crypto.randomBytes(4);
  const body = Buffer.from(b);
  for (let i = 0; i < body.length; i++) body[i] ^= m[i % 4];
  s.write(Buffer.concat([Buffer.from([0x81, 0x80 | b.length]), m, body]));
}

s.on("data", (d) => {
  buf = Buffer.concat([buf, d]);
  if (!hdrDone) {
    const i = buf.indexOf("\r\n\r\n");
    if (i < 0) return;
    buf = buf.subarray(i + 4);
    hdrDone = true;
    send(JSON.stringify({ type: "subscribe", keys: ["cpu.total.util"], intervalMs: 1000 }));
  }
  // 文本帧（服务端不掩码）：0x81 len（<126）
  while (buf.length >= 2) {
    const op = buf[0] & 0x0f;
    let len = buf[1] & 0x7f;
    let off = 2;
    if (len === 126) { len = buf.readUInt16BE(2); off = 4; }
    else if (len === 127) { len = Number(buf.readBigUInt64BE(2)); off = 10; }
    if (buf.length < off + len) break;
    const payload = buf.subarray(off, off + len).toString("utf8");
    buf = buf.subarray(off + len);
    if (op !== 0x1) continue;
    let m;
    try { m = JSON.parse(payload); } catch { continue; }
    if (m.type === "cast_hello") {
      hello = true;
      console.log("HELLO castId=" + (m.cast && m.cast.castId) + " state=" + (m.cast && m.cast.state) +
        " progress=" + JSON.stringify(m.cast && m.cast.progress));
      if (!acked) { acked = true; send(JSON.stringify({ type: "cast_ack", castId: m.cast.castId, lastSeq: 0 })); }
    } else if (m.type === "cast_chunk") chunks++;
    else if (m.type === "cast_progress") { prog++; console.log("PROGRESS " + JSON.stringify(m.progress)); }
    else if (m.type === "cast_end") console.log("END progress=" + JSON.stringify(m.cast && m.cast.progress));
  }
});
setTimeout(() => {
  console.log("SUMMARY hello=" + hello + " chunks=" + chunks + " progress=" + prog);
  process.exit(0);
}, waitMs);