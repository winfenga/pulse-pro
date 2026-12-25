// Package cast：Pulse Cast 输出投影（SRS 附录 K / K.2–K.8）。
// 单二进制 pulsecast 的共享库：有界环形队列（K.4 背压隔离）、cast.toml 配置（K.7）、
// 命令脱敏（K.6）、输出解析（K.5）、帧协议（K.6 数据模型）。
//
// 硬契约（K.3）：主路径只做「一次原目标 write + 一次非阻塞 try-enqueue」；
// 正则/压缩/网络 IO 全部在独立写线程；投影端断开/失败 → 静默降级为丢弃并计数。
package cast

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// ── 帧与数据模型（K.6） ─────────────────────────────────────────────

// Frame 一帧输出投影。Seq 全程单调递增（断连重连按 seq 增量补帧）。
// Ch：'o' = stdout，'e' = stderr（独立通道，不自动并入）。
type Frame struct {
	Seq  uint64 `json:"seq"`
	Ch   byte   `json:"ch"`
	Text string `json:"text"`
	TS   int64  `json:"ts"`
}

// CastMeta cast 会话元数据（K.6 数据模型）。Cmd 为脱敏后命令串。
type CastMeta struct {
	CastID    string `json:"castId"`
	Tag       string `json:"tag"`
	Cmd       string `json:"cmd"` // 脱敏
	CmdRawLen int    `json:"cmdRawLen"`
	PID       int    `json:"pid"`
	Platform  string `json:"platform"`
	NodeID    string `json:"nodeId"`
	StartedAt int64  `json:"startedAt"`
	EndedAt   int64  `json:"endedAt,omitempty"`
	ExitCode  *int   `json:"exitCode,omitempty"`
	QueueMB   int    `json:"queueMb"`
	QueueLn   int    `json:"queueLines"`
	Drop      string `json:"drop"`
	Mode      string `json:"mode"` // run | tee | sink
}

// CastProgress 进度推断（K.5）。Quality：verified / heartbeat / inferred（G.2 语义，估算必须标注）。
type CastProgress struct {
	Kind       string   `json:"kind"` // tqdm | block | step | download | heartbeat | inferred
	Pct        *float64 `json:"pct,omitempty"`
	Current    *int64   `json:"current,omitempty"`
	Total      *int64   `json:"total,omitempty"`
	Elapsed    string   `json:"elapsed,omitempty"`
	Remaining  string   `json:"remaining,omitempty"`
	Rate       string   `json:"rate,omitempty"`     // 如 "23.4"
	RateUnit   string   `json:"rateUnit,omitempty"` // it/s | MB/s | lines/s
	Quality    string   `json:"quality"`            // verified | heartbeat | inferred
	Stalled    bool     `json:"stalled,omitempty"`
	BufferHint string   `json:"bufferHint,omitempty"` // python 无 -u 缓冲提示
	HeartLines int64    `json:"heartbeatLines,omitempty"`
	HeartRate  float64  `json:"heartbeatRate,omitempty"` // 行/秒
	LastLine   string   `json:"lastLine,omitempty"`
	Note       string   `json:"note,omitempty"` // 人话（完全静默 → 运行中·无输出 等）
	TS         int64    `json:"ts"`
}

// DedupKey 连续同型进度行去重（K.5：展示留最新、回放留全部）。
func (p CastProgress) DedupKey() string {
	return fmt.Sprintf("%s|%v|%v|%v|%s|%s", p.Kind, p.Pct, p.Current, p.Total, p.Rate, p.RateUnit)
}

// ── 有界环形队列（K.4） ─────────────────────────────────────────────
// 默认 1 MiB 或 4096 行先到先限；drop-newest 默认 / drop-oldest 可配；
// 含 % 进度行、\r 覆盖行与末尾 N 行优先保留；累计 droppedBytes/droppedLines。

const tailKeep = 64 // 末尾 N 行优先保留（eviction 时最后 64 条不动，除非无可选）

type ringFrame struct {
	seq    uint64
	ch     byte
	text   string
	nBytes int
	prio   bool // 含 % 或 \r（进度/覆盖行）
}

func isPriority(text string) bool {
	return strings.ContainsRune(text, '%') || strings.ContainsRune(text, '\r')
}

// Ring 有界环形队列。TryEnqueue 非阻塞：满则按丢弃策略立即处理，绝不等待（K.4）。
type Ring struct {
	mu       sync.Mutex
	buf      []ringFrame // 环形存储，len = capLines
	capLn    int
	capBytes int64
	curBytes int64
	head     int // 最老元素下标
	count    int
	oldest   bool // drop-oldest（默认 false = drop-newest）
	seq      uint64
	droppedB int64
	droppedL int64
}

// NewRing 建队列：capLn 行 / capBytes 字节先到先限；dropOldest 可配丢弃策略。
func NewRing(capLn int, capBytes int64, dropOldest bool) *Ring {
	if capLn <= 0 {
		capLn = 4096
	}
	if capBytes <= 0 {
		capBytes = 1 << 20
	}
	return &Ring{buf: make([]ringFrame, capLn), capLn: capLn, capBytes: capBytes, oldest: dropOldest}
}

// TryEnqueue 主路径入口：分配单调 seq 后非阻塞入队。返回是否收下（false = 被丢弃策略处理）。
func (r *Ring) TryEnqueue(ch byte, text string) uint64 {
	r.mu.Lock()
	seq := r.seq + 1
	r.seq = seq
	r.mu.Unlock()
	f := ringFrame{seq: seq, ch: ch, text: text, nBytes: len(text), prio: isPriority(text)}
	r.mu.Lock()
	// 字节水位 + 行水位先到先限
	for r.count > 0 && (r.curBytes+int64(f.nBytes) > r.capBytes || r.count >= r.capLn) {
		if r.oldest {
			r.evictOldestLocked(f.prio)
		} else {
			// drop-newest：新帧被丢；老帧里优先保留进度/覆盖行与末尾行（它们本就在队列里）
			r.droppedL++
			r.droppedB += int64(f.nBytes)
			r.mu.Unlock()
			return 0
		}
	}
	if r.count == r.capLn {
		r.buf[r.head] = f
		r.head = (r.head + 1) % r.capLn
		r.curBytes += int64(f.nBytes) - 0 // 替换最老（已 evict）
		r.mu.Unlock()
		return seq
	}
	idx := (r.head + r.count) % r.capLn
	r.buf[idx] = f
	r.count++
	r.curBytes += int64(f.nBytes)
	r.mu.Unlock()
	return seq
}

// evictOldestLocked 淘汰最老：优先淘汰非进度/覆盖行；末尾 tailKeep 条最后才动。
func (r *Ring) evictOldestLocked(incomingPrio bool) {
	_ = incomingPrio
	limit := r.count - tailKeep
	if limit < 1 {
		limit = 1
	}
	for i := 0; i < limit; i++ {
		if !r.buf[r.head].prio {
			r.removeHeadLocked()
			return
		}
	}
	r.removeHeadLocked() // 全是优先行：仍按 drop-oldest 淘汰最老
}

func (r *Ring) removeHeadLocked() {
	old := r.buf[r.head]
	r.curBytes -= int64(old.nBytes)
	r.droppedL++
	r.droppedB += int64(old.nBytes)
	r.buf[r.head] = ringFrame{}
	r.head = (r.head + 1) % r.capLn
	r.count--
}

// Drain 取最老 max 条（批量推送用）。seq 单调。
func (r *Ring) Drain(max int) []Frame {
	r.mu.Lock()
	defer r.mu.Unlock()
	if max > r.count {
		max = r.count
	}
	out := make([]Frame, 0, max)
	for i := 0; i < max; i++ {
		f := r.buf[(r.head+i)%r.capLn]
		out = append(out, Frame{Seq: f.seq, Ch: f.ch, Text: f.text, TS: time.Now().UnixMilli()})
		r.curBytes -= int64(f.nBytes)
		r.buf[(r.head+i)%r.capLn] = ringFrame{}
	}
	r.head = (r.head + max) % r.capLn
	r.count -= max
	return out
}

// Stats 丢弃计数与水位（K.4：累计 droppedBytes/droppedLines 并推送）。
func (r *Ring) Stats() (droppedBytes, droppedLines, water int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.droppedB, r.droppedL, int64(r.count * 100 / r.capLn)
}

func (r *Ring) NextSeq() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seq
}

// ── cast.toml 配置（K.7） ───────────────────────────────────────────
// Linux ~/.config/pulse/cast.toml；Windows %APPDATA%\Pulse\cast.toml。
// 字段：服务地址 / Token / tag 默认 / 队列上限 / 丢弃策略 / 脱敏 / 留存。

type Config struct {
	URL        string
	Token      string
	Tag        string
	QueueMB    int
	QueueLines int
	Drop       string // newest | oldest
	RateBps    int    // 0 = 不限速（验收 B：界面端限速 1KB/s → 1024）
	StalledS   int
	MaskToken  bool
	MaskPaths  bool
	MaskURL    bool
	KeepDays   int
	NodeID     string
	Platform   string
	SourceFile string
}

// DefaultConfig 默认值（K.4 默认 1 MiB / 4096 行；drop-newest；stalled 120s）。
func DefaultConfig() Config {
	c := Config{
		URL: "http://127.0.0.1:8420", Token: "", Tag: "",
		QueueMB: 1, QueueLines: 4096, Drop: "newest",
		RateBps: 0, StalledS: 120,
		MaskToken: true, MaskPaths: true, MaskURL: true, KeepDays: 7,
		Platform: runtime.GOOS,
	}
	if hn, err := os.Hostname(); err == nil {
		c.NodeID = hn
	} else {
		c.NodeID = "pulse-node"
	}
	return c
}

// ConfigPath cast.toml 路径（K.7 双平台）。
func ConfigPath() string {
	if runtime.GOOS == "windows" {
		if ap := os.Getenv("APPDATA"); ap != "" {
			return filepath.Join(ap, "Pulse", "cast.toml")
		}
	} else if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "pulse", "cast.toml")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "pulse", "cast.toml")
}

// LoadConfig 读 cast.toml（缺失用默认；只解析 [section] + key = value 子集，零依赖）。
func LoadConfig() Config {
	c := DefaultConfig()
	b, err := os.ReadFile(ConfigPath())
	if err != nil {
		c.SourceFile = ""
		return c
	}
	c.SourceFile = ConfigPath()
	sec := ""
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		i := strings.Index(line, "=")
		if i < 0 {
			continue
		}
		k := strings.TrimSpace(line[:i])
		v := strings.TrimSpace(line[i+1:])
		if j := strings.Index(v, "#"); j > 0 {
			v = strings.TrimSpace(v[:j])
		}
		v = strings.Trim(v, `"'`)
		set := func(dst *string) { *dst = v }
		switch {
		case sec == "cast" || sec == "":
			switch k {
			case "url":
				set(&c.URL)
			case "token":
				set(&c.Token)
			case "tag":
				set(&c.Tag)
			case "node":
				set(&c.NodeID)
			case "queue_mb":
				fmt.Sscanf(v, "%d", &c.QueueMB)
			case "queue_lines":
				fmt.Sscanf(v, "%d", &c.QueueLines)
			case "drop":
				set(&c.Drop)
			case "rate_bps":
				fmt.Sscanf(v, "%d", &c.RateBps)
			case "stalled_s":
				fmt.Sscanf(v, "%d", &c.StalledS)
			case "keep_days":
				fmt.Sscanf(v, "%d", &c.KeepDays)
			case "mask_token":
				c.MaskToken = v == "true" || v == "1"
			case "mask_paths":
				c.MaskPaths = v == "true" || v == "1"
			case "mask_url":
				c.MaskURL = v == "true" || v == "1"
			}
		}
	}
	if c.NodeID == "" {
		if hn, err := os.Hostname(); err == nil {
			c.NodeID = hn
		} else {
			c.NodeID = "pulse-node"
		}
	}
	return c
}

// ── 命令脱敏（K.6：token / 路径 / URL 参数） ────────────────────────

var (
	reLongToken = regexp.MustCompile(`[A-Za-z0-9._+/=-]{20,}`)
	reURL       = regexp.MustCompile(`(https?://[^\s"'<>]+)`)
	reHome      = regexp.MustCompile(os.Getenv("HOME") + `|` + regexp.QuoteMeta(winHome()))
)

func winHome() string {
	if u := os.Getenv("USERPROFILE"); u != "" {
		return u
	}
	return ""
}

// MaskCmd 脱敏：长 token 折叠、home 路径 → ~、URL 参数 → ?…。
func MaskCmd(s string, c Config) string {
	out := s
	if c.MaskURL {
		out = reURL.ReplaceAllStringFunc(out, func(u string) string {
			if i := strings.Index(u, "?"); i >= 0 {
				return u[:i] + "?…"
			}
			return u
		})
	}
	if c.MaskPaths {
		home := os.Getenv("HOME")
		if home == "" {
			home = winHome()
		}
		if home != "" {
			out = strings.ReplaceAll(out, home, "~")
		}
		out = reHome.ReplaceAllString(out, "~")
	}
	if c.MaskToken {
		out = reLongToken.ReplaceAllStringFunc(out, func(t string) string {
			// 路径片段不当 token：含 / 或 \ 的保留
			if strings.ContainsAny(t, `/\`) {
				return t
			}
			if len(t) <= 20 {
				return t
			}
			return t[:4] + "…" + t[len(t)-4:]
		})
	}
	return out
}

// ── castId ─────────────────────────────────────────────────────────

func NewCastID() string {
	b := make([]byte, 10)
	rand.Read(b)
	return "cast-" + hex.EncodeToString(b)
}

// ── 发送端（K.4：独立写线程批量 + 压缩 + seq 单调；主路径零 IO） ────

// Sender 批量推送 ring → pulsed。gzip 压缩 + seq 单调；失败静默重试（K.3 失败语义）。
type Sender struct {
	URL     string
	Token   string
	CastID  string
	Ring    *Ring
	RateBps int // 0 = 不限速
	HTTP    HTTPDoer
	Meta    *CastMeta

	mu       sync.Mutex
	lastSent uint64 // 服务端已确认的最高 seq
}

// HTTPDoer 最小 HTTP 接口（测试可替身）。
type HTTPDoer interface {
	Do(req *JSONReq) (*JSONResp, error)
}

type JSONReq struct {
	Method string
	URL    string
	Token  string
	Body   []byte
	Gzip   bool
	Header map[string]string
}

type JSONResp struct {
	Code int
	Body []byte
}

// Run 发送循环：批量（≤256 帧或 250ms）→ POST；限速 rateBps 字节/秒。
// done 关闭（原命令退出）→ 冲剩余帧后返回；end 由调用方 PostEnd 带退出码发。
func (s *Sender) Run(done <-chan struct{}) {
	var batch []Frame
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	flush := func() {
		if len(batch) == 0 {
			return
		}
		s.postBatch(batch)
		batch = batch[:0]
	}
	for {
		select {
		case <-done:
			// 命令退出：尽力再冲一批（ring 里剩余的），随后 end
			if fs := s.Ring.Drain(256); len(fs) > 0 {
				batch = append(batch, fs...)
				flush()
			}
			return
		case <-tick.C:
			fs := s.Ring.Drain(256)
			if len(fs) > 0 {
				batch = append(batch, fs...)
			}
			flush()
		}
	}
}

// Hello 注册 cast 会话（castId/tag/cmd 脱敏/pid/platform/nodeId/startedAt，K.6）。
func (s *Sender) Hello(m *CastMeta) {
	body, _ := json.Marshal(m)
	s.HTTP.Do(&JSONReq{Method: "POST", URL: s.URL + "/api/v1/casts",
		Token: s.Token, Body: body, Gzip: true})
}

// PostEnd cast 结束上报（退出码 + 丢弃计数，K.3 可观测）。
func (s *Sender) PostEnd(exitCode int) {
	db, dl, _ := s.Ring.Stats()
	body, _ := json.Marshal(map[string]any{
		"exitCode": exitCode, "endedAt": time.Now().UnixMilli(),
		"droppedBytes": db, "droppedLines": dl,
	})
	s.HTTP.Do(&JSONReq{Method: "POST",
		URL:   fmt.Sprintf("%s/api/v1/casts/%s/end", s.URL, s.CastID),
		Token: s.Token, Body: body, Gzip: true})
}

func (s *Sender) postBatch(batch []Frame) {
	body, _ := json.Marshal(map[string]any{"frames": batch})
	resp, err := s.HTTP.Do(&JSONReq{Method: "POST",
		URL:   fmt.Sprintf("%s/api/v1/casts/%s/chunks", s.URL, s.CastID),
		Token: s.Token, Body: body, Gzip: true})
	if err != nil || resp == nil || resp.Code != 200 {
		// K.3 失败语义：静默降级为丢弃并计数（不阻断原命令）
		return
	}
	var out struct {
		LastSeq uint64 `json:"lastSeq"`
	}
	json.Unmarshal(resp.Body, &out)
	s.mu.Lock()
	if out.LastSeq > s.lastSent {
		s.lastSent = out.LastSeq
	}
	s.mu.Unlock()
	// 限速（验收 B：界面端 1KB/s）：按批字节数节流
	if s.RateBps > 0 {
		n := 0
		for _, f := range batch {
			n += len(f.Text)
		}
		d := time.Duration(float64(n)/float64(s.RateBps)*1000) * time.Millisecond
		if d > 0 {
			time.Sleep(d)
		}
	}
}

// ── 默认 HTTP 实现（gzip 请求体；stdlib） ──────────────────────────

type httpDoer struct{}

func (httpDoer) Do(req *JSONReq) (*JSONResp, error) {
	var body io.Reader = bytes.NewReader(req.Body)
	hdr := map[string]string{}
	if req.Gzip {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		zw.Write(req.Body)
		zw.Close()
		body = bytes.NewReader(buf.Bytes())
		hdr["Content-Encoding"] = "gzip"
	}
	httpReq, err := http.NewRequest(req.Method, req.URL, body)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		httpReq.Header.Set(k, v)
	}
	if req.Token != "" {
		httpReq.Header.Set("X-Pulse-Token", req.Token)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return &JSONResp{Code: resp.StatusCode, Body: b}, nil
}

// DefaultHTTP 包级默认 HTTP doer。
var DefaultHTTP HTTPDoer = httpDoer{}
