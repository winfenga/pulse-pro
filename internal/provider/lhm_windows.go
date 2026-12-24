//go:build windows

package provider

// LibreHardwareMonitor 适配（SRS E.2 / E.8）：LHM 0.9.5+ 移除 WMI 提供者，
// 改读其 Remote Web Server 的 /data.json（Options → Remote Web Server，默认端口 8085）。
// LHM 承担 Windows 侧的 CPU 封装功耗 / CPU 与 GPU 温度 / 风扇 / 时钟（PDH 与 D3DKMT 覆盖不到的域）。
// 未安装或未开 Web Server 时如实标 unsupported，不补 0。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// lhm 0.9.6 /data.json 是树：{id,Text,Value(string 带单位),Min,Max,Type,Children}。
// 旧版扁平分组（Temperature:[{Name,Value}]）不存在，按树遍历 + 文本解析取值。
type lhmNode struct {
	ID       int       `json:"id"`
	Text     string    `json:"Text"`
	Value    string    `json:"Value"`
	Min      string    `json:"Min"`
	Max      string    `json:"Max"`
	Type     string    `json:"Type"`
	Children []lhmNode `json:"Children"`
}

type lhmLeaf struct {
	Path string // 父链 Text/...，用于区分 CPU/GPU/存储同名传感器
	Text string
	Type string
	Val  float64
	OK   bool
}

// lhmNum 解析 "49.4 °C" / "1930.0 MHz" / "0.5 %" 的数值前缀。
func lhmNum(s string) (float64, bool) {
	i := 0
	for i < len(s) {
		c := s[i]
		if (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '+' || c == 'e' || c == 'E' {
			i++
			continue
		}
		break
	}
	if i == 0 {
		return 0, false
	}
	var f float64
	if _, err := fmt.Sscanf(s[:i], "%g", &f); err != nil {
		return 0, false
	}
	return f, true
}

func lhmWalk(n lhmNode, path string, out *[]lhmLeaf) {
	p := n.Text
	if path != "" {
		p = path + "/" + n.Text
	}
	if len(n.Children) == 0 {
		v, ok := lhmNum(n.Value)
		*out = append(*out, lhmLeaf{Path: p, Text: n.Text, Type: n.Type, Val: v, OK: ok})
		return
	}
	for _, c := range n.Children {
		lhmWalk(c, p, out)
	}
}

// lhmReadings 归一化后的 LHM 读数（缺项为 ok=false，不补 0）。
type lhmReadings struct {
	CPUTempC    float64
	CPUTempOK   bool
	GPUTempC    float64
	GPUTempOK   bool
	CPUWatts    float64
	CPUWattsOK  bool
	GPUWatts    float64
	GPUWattsOK  bool
	GPUUtilPct  float64
	GPUUtilOK   bool
	FanRPM      float64
	FanRPMOK    bool
	ClockMHz    float64
	ClockMHzOK  bool
	StorageTemp float64
	StoreOK     bool
}

type lhmLayer struct {
	mu       sync.Mutex
	url      string
	latest   lhmReadings
	haveData bool
	lastAt   time.Time
}

func newLHMLayer() *lhmLayer {
	return &lhmLayer{url: "http://127.0.0.1:8085/data.json"}
}

// probe 探测 LHM Web Server 是否在位（1.5s 超时）。
func (l *lhmLayer) probe() bool {
	c := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := c.Get(l.url)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == 200
}

// fetch 取一次并归一化。按 Type + 父链/名称匹配（Tctl/Tdie、Package、GPU Core、Composite Temperature 等）。
func (l *lhmLayer) fetch() {
	c := &http.Client{Timeout: 2500 * time.Millisecond}
	resp, err := c.Get(l.url)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return
	}
	var root lhmNode
	if json.NewDecoder(resp.Body).Decode(&root) != nil {
		return
	}
	var leaves []lhmLeaf
	lhmWalk(root, "", &leaves)
	r := lhmReadings{}
	// pick(typ, 名称匹配, 父链匹配可选)：名称/父链任一命中即取。
	pick := func(typ string, names ...string) (float64, bool) {
		for _, s := range leaves {
			if s.Type != typ || !s.OK {
				continue
			}
			for _, want := range names {
				if strings.Contains(s.Text, want) || strings.Contains(s.Path, want) {
					return s.Val, true
				}
			}
		}
		return 0, false
	}
	r.CPUTempC, r.CPUTempOK = pick("Temperature", "Tctl", "Tdie", "CPU Package")
	// 注意：CPU 硬件节点名也含 "Radeon Graphics"（5700U iGPU 款），GPU 温度只认真正的 GPU 节点名。
	r.GPUTempC, r.GPUTempOK = pick("Temperature", "Radeon(TM) Graphics", "GPU Hot Spot")
	r.CPUWatts, r.CPUWattsOK = pick("Power", "CPU Package", "Package")
	r.GPUWatts, r.GPUWattsOK = pick("Power", "GPU")
	r.GPUUtilPct, r.GPUUtilOK = pick("Load", "GPU Core", "GPU")
	r.FanRPM, r.FanRPMOK = pick("Fan", "GPU", "Chassis", "System")
	r.ClockMHz, r.ClockMHzOK = pick("Clock", "Cores (Average)", "Core Clock", "GPU Core")
	r.StorageTemp, r.StoreOK = pick("Temperature", "Composite Temperature", "Temperature #1")
	l.mu.Lock()
	l.latest, l.haveData, l.lastAt = r, true, time.Now()
	l.mu.Unlock()
}

func (l *lhmLayer) start() {
	if !l.probe() {
		return
	}
	l.fetch()
	go func() {
		for range time.Tick(5 * time.Second) {
			l.fetch()
		}
	}()
}

func (l *lhmLayer) readings() (lhmReadings, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.latest, l.haveData
}
