// Package cluster：多机汇集（SRS 2.6 / M5 / G.1 /api/v1/nodes）。
//
// 两种收集方式，可并存：
//   - push：对端 pulsed 用 -peer <url> 把每拍快照 POST 到本节点 /api/v1/ingest；
//   - pull：本节点 POST /api/v1/nodes {url} 手动添加，起轮询器拉对端 metrics/processes/alerts。
//
// 口径（2.6）：汇总节点对单机指标做**降采样存储**（每节点保留最新快照 + 按分钟桶的降采样历史），
// 总览只读最新值与告警数；来源如实标注 self / push / pull / mdns，不混淆。
package cluster

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"pulsepro/internal/model"
)

// Broadcaster 由 server.Hub 实现（避免 cluster -> server 的导入环）。
type Broadcaster interface {
	BroadcastSamples(samples []model.Sample)
	Broadcast(obj any)
}

// NodeEntry 一个被汇集的节点。
type NodeEntry struct {
	NodeID    string                       `json:"nodeId"`
	Platform  string                       `json:"platform"`
	Kernel    string                       `json:"kernelOrBuild,omitempty"`
	Origin    string                       `json:"origin"` // self | push | pull | mdns
	URL       string                       `json:"url,omitempty"`
	Token     string                       `json:"token,omitempty"` // 对端 token（pull/mdns 用；空=用本节点 token）
	LastSeen  int64                        `json:"lastSeen"`
	Latest    map[string]model.Sample      `json:"-"`
	Agg       map[int64]map[string]float64 `json:"-"` // 分钟桶 -> key -> 均值（降采样，2.6）
	ProcCount int                          `json:"processCount"`
	TopProc   string                       `json:"topProcess,omitempty"`
	Alerts    *int                         `json:"alerts,omitempty"` // 推送方自带的活动告警数；null=未知
	SampleSeq uint64                       `json:"seq"`
}

// Aggregator 汇总器。
type Aggregator struct {
	mu     sync.RWMutex
	nodes  map[string]*NodeEntry
	hub    Broadcaster
	token  string
	client *http.Client
	tdb    *model.TDB // §6.14④：对端样本落盘（node 维度），nil = 不落
}

func NewAggregator(selfNodeID, token string, hub Broadcaster) *Aggregator {
	a := &Aggregator{nodes: map[string]*NodeEntry{}, hub: hub, token: token,
		client: &http.Client{Timeout: 4 * time.Second}}
	a.nodes[selfNodeID] = &NodeEntry{NodeID: selfNodeID, Origin: "self", LastSeen: time.Now().UnixMilli()}
	return a
}

// SetTDB 让汇总器把对端样本（带 NodeID）落盘，供历史回看按 node 查询（§6.14④）。
func (a *Aggregator) SetTDB(t *model.TDB) {
	a.mu.Lock()
	a.tdb = t
	a.mu.Unlock()
}

// Ingest 收一个节点的推送（push 模式）。samples 里的 nodeId 以 body 的为准。
func (a *Aggregator) Ingest(nodeID, platform, kernel string, samples []model.Sample,
	procs []model.ProcessInfo, alerts *int) {
	a.mu.Lock()
	n := a.nodes[nodeID]
	if n == nil {
		// 同 nodeId 复用已有条目（手动添加/mdns 建的 key 是 nodeID@url，避免旁路出重复条目）
		for _, e := range a.nodes {
			if e.NodeID == nodeID {
				n = e
				break
			}
		}
	}
	if n == nil {
		n = &NodeEntry{NodeID: nodeID, Origin: "push"}
		a.nodes[nodeID] = n
	}
	n.Platform, n.Kernel = platform, kernel
	n.LastSeen = time.Now().UnixMilli()
	if n.Latest == nil {
		n.Latest = map[string]model.Sample{}
		n.Agg = map[int64]map[string]float64{}
	}
	// 降采样：分钟桶均值（2.6「汇总节点对单机指标降采样存储」）
	bucket := time.Now().UnixMilli() / 60000 * 60000
	b := n.Agg[bucket]
	if b == nil {
		b = map[string]float64{}
		n.Agg[bucket] = b
		if len(n.Agg) > 180 { // 保留 3 小时分钟桶
			old := bucket - 181*60000
			for k := range n.Agg {
				if k <= old {
					delete(n.Agg, k)
				}
			}
		}
	}
	for _, s := range samples {
		s.NodeID = nodeID
		n.Latest[s.MetricKey] = s
		if s.Value != nil {
			b[s.MetricKey] = s.Val()
		}
		if s.Seq > n.SampleSeq {
			n.SampleSeq = s.Seq
		}
	}
	n.ProcCount = len(procs)
	if len(procs) > 0 {
		top := procs[0]
		for _, p := range procs {
			if p.CPUUtilPct > top.CPUUtilPct {
				top = p
			}
		}
		n.TopProc = fmt.Sprintf("%s(%.1f%%)", top.Name, top.CPUUtilPct)
	}
	n.Alerts = alerts
	a.mu.Unlock()
	// §6.14④：对端样本如实落盘（node=nodeID），hub 历史不再只有内存分钟桶
	a.mu.RLock()
	sink := a.tdb
	a.mu.RUnlock()
	if sink != nil {
		for i := range samples {
			samples[i].NodeID = nodeID
		}
		sink.Append(samples)
	}
	// WS 广播（G.1 samples 帧带 nodeId，客户端按节点分流）
	if a.hub != nil && len(samples) > 0 {
		a.hub.BroadcastSamples(samples)
	}
}

// UpsertManual 手动添加节点（pull 模式）；mdns 发现也走这里并改 origin。
// token 为对端 token（可空：空=轮询时用本节点自己的 token，对端 token 不同会 401）。
func (a *Aggregator) UpsertManual(nodeID, url, origin, token string) *NodeEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := nodeID + "@" + url
	n := a.nodes[key]
	if n == nil {
		n = &NodeEntry{NodeID: nodeID, Origin: origin, URL: url}
		a.nodes[key] = n
	}
	n.URL, n.LastSeen = url, time.Now().UnixMilli()
	n.Token = token
	if origin == "mdns" {
		n.Origin = "mdns"
	}
	return n
}

func (a *Aggregator) Remove(nodeKey string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.nodes[nodeKey]; !ok {
		return 0
	}
	delete(a.nodes, nodeKey)
	return 1
}

// Snapshot 总览用：每节点的最新关键指标（2.6「一览所有机器的 CPU/功耗/温度/告警数」）。
func (a *Aggregator) Snapshot() []map[string]any {
	a.mu.RLock()
	entries := make([]*NodeEntry, 0, len(a.nodes))
	for _, n := range a.nodes {
		entries = append(entries, n)
	}
	a.mu.RUnlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].NodeID < entries[j].NodeID })
	out := []map[string]any{}
	for _, n := range entries {
		a.mu.RLock()
		latest := map[string]model.Sample{}
		for k, v := range n.Latest {
			latest[k] = v
		}
		a.mu.RUnlock()
		get := func(k string) *float64 {
			if s, ok := latest[k]; ok && s.Value != nil {
				return s.Value
			}
			return nil
		}
		maxTemp := func(prefixes ...string) *float64 {
			var mx *float64
			for k, s := range latest {
				if !strings.HasSuffix(k, "temp_c") {
					continue
				}
				if s.Value == nil {
					continue
				}
				for _, p := range prefixes {
					if strings.Contains(k, p) {
						if mx == nil || *s.Value > *mx {
							v := *s.Value
							mx = &v
						}
						break
					}
				}
			}
			return mx
		}
		out = append(out, map[string]any{
			"nodeId": n.NodeID, "platform": n.Platform, "origin": n.Origin, "url": n.URL,
			"lastSeen": n.LastSeen, "seq": n.SampleSeq, "processCount": n.ProcCount,
			"topProcess": n.TopProc, "alerts": n.Alerts,
			"cpuUtil": get("cpu.total.util"), "memUsedPercent": get("memory.used.percent"),
			"powerCpu": get("power.cpu.package"), "powerGpu": get("power.gpu.0.watts"),
			"cpuTemp": maxTemp("cpu", "core", "k10", "package", "tctl", "tdie"),
			"gpuTemp": maxTemp("gpu", "amdgpu", "radeon", "nvidia"),
		})
	}
	return out
}

// PollOnce 拉一个 pull 节点的最新数据（metrics + processes + alerts 计数）。
func (a *Aggregator) PollOnce(n *NodeEntry) {
	if n.URL == "" {
		return
	}
	base := strings.TrimSuffix(n.URL, "/")
	tok := n.Token
	if tok == "" {
		tok = a.token
	}
	var metrics struct {
		Status  string         `json:"status"`
		Samples []model.Sample `json:"samples"`
	}
	if err := a.getJSON(base+"/api/v1/metrics", tok, &metrics); err != nil {
		return
	}
	var pr struct {
		Processes []model.ProcessInfo `json:"processes"`
	}
	_ = a.getJSON(base+"/api/v1/processes", tok, &pr)
	var al struct {
		Active []model.Alert `json:"active"`
	}
	_ = a.getJSON(base+"/api/v1/alerts", tok, &al)
	cnt := len(al.Active)
	plat := ""
	if len(metrics.Samples) > 0 {
		plat = metrics.Samples[0].Platform
	}
	// 对端 token 不同 → 401：三样全空就不 Ingest，避免凭空多出一条 push 条目（2.6 如实）
	if plat == "" && len(metrics.Samples) == 0 && len(pr.Processes) == 0 {
		return
	}
	a.Ingest(n.NodeID, plat, "", metrics.Samples, pr.Processes, &cnt)
}

func (a *Aggregator) getJSON(url, tok string, out any) error {
	req, _ := http.NewRequest("GET", url+"?token="+tok, nil)
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return json.Unmarshal(b, out)
}

// PollLoop 周期拉全部 pull/mdns 节点。
func (a *Aggregator) PollLoop(ctx <-chan struct{}, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx:
			return
		case <-t.C:
			a.mu.RLock()
			targets := []*NodeEntry{}
			for _, n := range a.nodes {
				if n.URL != "" {
					targets = append(targets, n)
				}
			}
			a.mu.RUnlock()
			for _, n := range targets {
				a.PollOnce(n)
			}
		}
	}
}

// PushLoop：本节点作为推送方，把每拍快照 POST 到 -peer。
func PushLoop(peerURL, token, nodeID string, interval time.Duration,
	collect func() ([]model.Sample, []model.ProcessInfo, []model.Sample, *int)) {
	client := &http.Client{Timeout: 4 * time.Second}
	t := time.NewTicker(interval)
	defer t.Stop()
	for range t.C {
		samples, procs, psamples, alerts := collect()
		all := append(append([]model.Sample{}, samples...), psamples...)
		body, _ := json.Marshal(map[string]any{
			"nodeId": nodeID, "samples": all, "processes": procs, "alerts": alerts,
		})
		req, _ := http.NewRequest("POST", strings.TrimSuffix(peerURL, "/")+"/api/v1/ingest?token="+token,
			bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}
}
