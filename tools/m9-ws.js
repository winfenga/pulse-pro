// M9 WS 帧自检（G.1 / N7）：hello + capabilities + samples + error(bad_json/unknown_type)
// 用法：node tools/m9-ws.js [port] [token]
const [port = 8420, token = 'demo1234'] = process.argv.slice(2)
const url = `ws://127.0.0.1:${port}/ws/v1/stream?token=${token}`
const ws = new WebSocket(url)
const seen = { hello: false, capabilities: false, samples: false, errBad: false, errUnknown: false }
let sent = false
ws.onopen = () => {
  ws.send(JSON.stringify({ type: 'subscribe', keys: ['cpu.total.util'] }))
}
ws.onmessage = (ev) => {
  let m
  try { m = JSON.parse(ev.data) } catch { return }
  if (m.type === 'hello') seen.hello = true
  if (m.type === 'capabilities') {
    seen.capabilities = true
    seen.capsEntries = m.caps && m.caps.entries ? m.caps.entries.length : -1
  }
  if (m.type === 'samples') seen.samples = true
  if (m.type === 'error') {
    if (m.code === 'bad_json') seen.errBad = true
    if (m.code === 'unknown_type') seen.errUnknown = true
  }
  if (!sent && seen.capabilities) {
    sent = true
    ws.send('{bad json')                       // -> error bad_json
    ws.send(JSON.stringify({ type: 'nope' })) // -> error unknown_type
    setTimeout(() => {
      console.log(JSON.stringify({ ...seen, ok: seen.hello && seen.capabilities && seen.samples && seen.errBad && seen.errUnknown }))
      ws.close()
    }, 1500)
  }
}
ws.onerror = (e) => { console.log('WS_ERR', e.message || ''); process.exit(1) }
setTimeout(() => { console.log('TIMEOUT', JSON.stringify(seen)); process.exit(1) }, 12000)