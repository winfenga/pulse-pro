package server

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"

	"pulsepro/internal/model"
)

// 最小 RFC6455 实现（仅标准库）：文本帧 + ping/pong + close。
const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

type wsConn struct {
	conn net.Conn
	br   *bufio.Reader
	wmu  sync.Mutex
}

func upgradeWS(w http.ResponseWriter, r *http.Request) (*wsConn, error) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return nil, fmt.Errorf("not a websocket upgrade")
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		return nil, fmt.Errorf("missing Sec-WebSocket-Key")
	}
	h := sha1.New()
	h.Write([]byte(key + wsGUID))
	accept := base64.StdEncoding.EncodeToString(h.Sum(nil))
	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, fmt.Errorf("hijack unsupported")
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
	if _, err := conn.Write([]byte(resp)); err != nil {
		return nil, err
	}
	return &wsConn{conn: conn, br: brw.Reader}, nil
}

func (c *wsConn) writeFrame(opcode byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	var hdr []byte
	n := len(payload)
	switch {
	case n < 126:
		hdr = []byte{0x80 | opcode, byte(n)}
	case n < 65536:
		hdr = []byte{0x80 | opcode, 126, 0, 0}
		binary.BigEndian.PutUint16(hdr[2:4], uint16(n))
	default:
		hdr = []byte{0x80 | opcode, 127, 0, 0, 0, 0, 0, 0, 0, 0}
		binary.BigEndian.PutUint64(hdr[2:10], uint64(n))
	}
	buf := append(hdr, payload...)
	_, err := c.conn.Write(buf)
	return err
}

func (c *wsConn) writeText(payload []byte) error { return c.writeFrame(1, payload) }

// ReadFrame 返回 opcode 与已解掩码的 payload。
func (c *wsConn) ReadFrame() (byte, []byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
		return 0, nil, err
	}
	opcode := hdr[0] & 0x0f
	masked := hdr[1]&0x80 != 0
	plen := int(hdr[1] & 0x7f)
	var ext [8]byte
	switch plen {
	case 126:
		if _, err := io.ReadFull(c.br, ext[:2]); err != nil {
			return 0, nil, err
		}
		plen = int(binary.BigEndian.Uint16(ext[:2]))
	case 127:
		if _, err := io.ReadFull(c.br, ext[:8]); err != nil {
			return 0, nil, err
		}
		plen = int(binary.BigEndian.Uint64(ext[:8]))
	}
	if plen > 1<<20 {
		return 0, nil, fmt.Errorf("frame too large: %d", plen)
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(c.br, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	payload := make([]byte, plen)
	if _, err := io.ReadFull(c.br, payload); err != nil {
		return 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return opcode, payload, nil
}

func (c *wsConn) Close() error { return c.conn.Close() }

// 调试开关（§6.1）：WS 帧/发送/ack 日志默认关，pulsed -debug 打开。
var (
	debugMu sync.RWMutex
	debugWS bool
)

// SetDebug 开启/关闭 WS 调试日志。
func SetDebug(on bool) {
	debugMu.Lock()
	debugWS = on
	debugMu.Unlock()
}

func dbg(format string, v ...any) {
	debugMu.RLock()
	on := debugWS
	debugMu.RUnlock()
	if on {
		log.Printf(format, v...)
	}
}

// Client 一个 WebSocket 连接：订阅键集合 + 发送队列。
type Client struct {
	ws     *wsConn
	hub    *Hub
	send   chan []byte
	mu     sync.Mutex
	keys   map[string]bool // 订阅键（allSub=false 时生效）
	allSub bool            // §6.2：subscribe(空)=全订阅；unsubscribe 清空并取消
	closed chan struct{}
	once   sync.Once
}

func (c *Client) subscribe(keys []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keys = map[string]bool{}
	for _, k := range keys {
		c.keys[k] = true
	}
	c.allSub = len(c.keys) == 0 // G.1：空 keys = 订阅全部
}

// unsubscribe（§6.2）：清空键并取消全订阅，之后不再推送 samples。
func (c *Client) unsubscribe() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keys = map[string]bool{}
	c.allSub = false
}

func (c *Client) filter(samples []model.Sample) []model.Sample {
	c.mu.Lock()
	all := c.allSub
	keys := c.keys
	c.mu.Unlock()
	if all {
		return samples
	}
	out := make([]model.Sample, 0, len(samples))
	for _, s := range samples {
		if keys[s.MetricKey] {
			out = append(out, s)
		}
	}
	return out
}

func (c *Client) close() { c.once.Do(func() { close(c.closed) }) }

// Hub 广播器：数据帧优先，慢客户端丢帧不阻塞（K.4 同原则）。
type Hub struct {
	mu      sync.RWMutex
	clients map[*Client]struct{}
}

func NewHub() *Hub { return &Hub{clients: map[*Client]struct{}{}} }

func (h *Hub) Add(c *Client) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
}

func (h *Hub) Remove(c *Client) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
	c.close()
}

// BroadcastSamples 按客户端订阅过滤后广播 samples 帧（G.1）。
func (h *Hub) BroadcastSamples(samples []model.Sample) {
	if len(samples) == 0 {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		out := c.filter(samples)
		if len(out) == 0 {
			continue
		}
		msg, _ := json.Marshal(map[string]any{"type": "samples", "samples": out})
		select {
		case c.send <- msg:
		default: // 慢客户端：丢弃本帧，计数留给 M2 审计
		}
	}
}

func (h *Hub) Broadcast(obj any) {
	msg, _ := json.Marshal(obj)
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		select {
		case c.send <- msg:
		default:
		}
	}
}
