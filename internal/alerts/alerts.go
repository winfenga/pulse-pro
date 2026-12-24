// Package alerts：告警引擎（SRS 2.3 / L.3 alerts / G.1 alert 帧）。
//
// 口径：
//   - 分级 info / warn / critical；状态 active / cleared（2.3「告警分级」）。
//   - 持续 N 秒才触发（sustainedS），避免抖动误报；恢复即发 cleared 事件。
//   - 异常基线（2.3「学习本机正常区间，偏离才告警」）：Sigma>0 的规则用滚动均值+kσ 动态阈值。
//   - 静音：Mute(id, on)，状态落盘 <data>/alerts-state.json；静音只降噪，不清除记录。
//   - 人话解释（2.3）：每条带 Message 模板渲染的结论与建议，不只给术语。
package alerts

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"pulsepro/internal/model"
)

// Rule 告警规则（内置默认 + -alerts JSON 覆盖/追加）。
type Rule struct {
	Key         string  `json:"key"`         // metricKey（支持 * 通配后缀，如 cooling.temp.*）
	Op          string  `json:"op"`          // gt | lt
	Threshold   float64 `json:"threshold"`   // 固定阈值（Baseline 模式下作为兜底）
	Level       string  `json:"level"`       // info | warn | critical
	SustainedS  int     `json:"sustainedS"`  // 持续秒数
	Sigma       float64 `json:"sigma"`       // >0 时启用基线偏离（mean+kσ）
	BaselineS   int     `json:"baselineS"`   // 基线窗口秒数（默认 300）
	MinSamples  int     `json:"minSamples"`  // 基线所需最少样本（不足则不告警，如实跳过）
	HumanReason string  `json:"humanReason"` // 人话解释模板（{v}/{th}/{key}/{unit} 占位）
	HumanTip    string  `json:"humanTip"`    // 建议动作
}

type state struct {
	id          string
	firstBreach int64 // ms
	active      bool
	startedAt   int64
	lastValue   float64
	lastTh      float64
	updatedAt   int64
}

// Engine 告警引擎（线程安全）。
type Engine struct {
	mu       sync.Mutex
	rules    []Rule
	states   map[string]*state
	recent   []model.Alert // 事件环（active/cleared 都进），上限 200
	muted    map[string]bool
	stateDir string
}

// New 创建引擎；stateDir 用于落盘静音状态与事件历史。
func New(rules []Rule, stateDir string) *Engine {
	e := &Engine{rules: rules, states: map[string]*state{}, muted: map[string]bool{}, stateDir: stateDir}
	e.Load()
	return e
}

func (e *Engine) Rules() []Rule {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Rule, len(e.rules))
	copy(out, e.rules)
	return out
}

// DefaultRules 内置规则（SRS 2.3：阈值 + 基线并存）。
func DefaultRules() []Rule {
	return []Rule{
		{Key: "cpu.total.util", Op: "gt", Threshold: 90, Level: model.LCritical, SustainedS: 5,
			HumanReason: "CPU 占用 {v}% 超过 {th}%", HumanTip: "看进程表 Top 与「进程占用」堆叠图定位大户"},
		{Key: "cpu.total.util", Op: "gt", Threshold: 0, Level: model.LInfo, Sigma: 3, BaselineS: 300, MinSamples: 20,
			HumanReason: "CPU 占用 {v}% 偏离本机基线（>均值+3σ）", HumanTip: "对照基线窗口判断是否偶发"},
		{Key: "memory.used.percent", Op: "gt", Threshold: 85, Level: model.LWarn, SustainedS: 10,
			HumanReason: "内存已用占比 {v}% 超过 {th}%", HumanTip: "看进程表 RSS/PSS 排序，留意泄漏趋势"},
		{Key: "power.cpu.package", Op: "gt", Threshold: 90, Level: model.LWarn, SustainedS: 10,
			HumanReason: "CPU 封装功耗 {v}W 超过 {th}W", HumanTip: "检查频率/负载；有节流时温度卡应同时偏高"},
		{Key: "power.gpu.0.watts", Op: "gt", Threshold: 175, Level: model.LWarn, SustainedS: 10,
			HumanReason: "GPU 功耗 {v}W 超过 {th}W", HumanTip: "看 GPU 利用率与显存进程归因"},
		{Key: "cooling.cpu.temp_c", Op: "gt", Threshold: 80, Level: model.LWarn, SustainedS: 10,
			HumanReason: "CPU 温度 {v}°C 超过 {th}°C", HumanTip: "看风扇转速是否跟上；不跟则查风扇曲线"},
		{Key: "cooling.cpu.temp_c", Op: "gt", Threshold: 90, Level: model.LCritical, SustainedS: 5,
			HumanReason: "CPU 温度 {v}°C 超过 {th}°C", HumanTip: "疑似节流，优先查散热与功耗墙"},
		{Key: "gpu.0.temp_c", Op: "gt", Threshold: 85, Level: model.LWarn, SustainedS: 10,
			HumanReason: "GPU 温度 {v}°C 超过 {th}°C", HumanTip: "看 GPU 风扇与机箱风道"},
		{Key: "psi.cpu.some", Op: "gt", Threshold: 30, Level: model.LWarn, SustainedS: 10,
			HumanReason: "CPU 压力（PSI some avg10）{v}% 超过 {th}%", HumanTip: "任务排队等 CPU，属争抢而非单纯占用高"},
		{Key: "battery.capacity.percent_capacity", Op: "lt", Threshold: 20, Level: model.LWarn, SustainedS: 0,
			HumanReason: "电池电量 {v}% 低于 {th}%", HumanTip: "查剩余时间与充电状态"},
	}
}

func (e *Engine) id(r Rule, key string) string {
	return key + "|" + r.Op + "|" + fmt.Sprintf("%g", r.Threshold) + "|" + r.Level + fmt.Sprintf("|b%g", r.Sigma)
}

// matches 规则键是否命中样本键（支持后缀 * 通配）。
func matches(ruleKey, key string) bool {
	if ruleKey == key {
		return true
	}
	if strings.HasSuffix(ruleKey, "*") {
		return strings.HasPrefix(key, strings.TrimSuffix(ruleKey, "*"))
	}
	return false
}

// Evaluate 用最新快照评估全部规则；返回「状态变化」的事件列表（active/cleared），供 WS alert 帧与落盘。
func (e *Engine) Evaluate(store *model.Store) []model.Alert {
	if store == nil {
		return nil
	}
	latest := store.Latest(nil)
	byKey := map[string]model.Sample{}
	for _, s := range latest {
		byKey[s.MetricKey] = s
	}
	now := time.Now().UnixMilli()
	e.mu.Lock()
	defer e.mu.Unlock()
	var events []model.Alert
	for _, r := range e.rules {
		// 收集命中键（一条规则可能命中多个键，如 cooling.temp.*）
		keys := []string{}
		for k := range byKey {
			if matches(r.Key, k) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			s := byKey[key]
			if s.Value == nil {
				continue // 缺失值不告警（不拿 0 冒充）
			}
			v := s.Val()
			th := r.Threshold
			if r.Sigma > 0 {
				w := r.BaselineS
				if w <= 0 {
					w = 300
				}
				min := r.MinSamples
				if min <= 0 {
					min = 10
				}
				pts := store.History(key, now-int64(w)*1000, now, 1000)
				if len(pts) < min {
					continue // 基线样本不足：如实跳过，不猜阈值
				}
				mean, sd := meanStd(pts)
				if sd <= 0 {
					continue
				}
				th = mean + r.Sigma*sd
				if r.Op == "lt" {
					th = mean - r.Sigma*sd
				}
			}
			breach := (r.Op == "lt" && v < th) || (r.Op == "gt" && v > th)
			id := e.id(r, key)
			st := e.states[id]
			if st == nil {
				st = &state{id: id}
				e.states[id] = st
			}
			if breach {
				if st.firstBreach == 0 {
					st.firstBreach = now
				}
				durS := int((now - st.firstBreach) / 1000)
				if st.active || durS >= r.SustainedS {
					if !st.active {
						st.active = true
						st.startedAt = now
						events = append(events, e.mk(r, key, id, model.AActive, v, th, now, durS, store))
					}
					st.lastValue, st.lastTh, st.updatedAt = v, th, now
				}
			} else if st.active {
				st.active = false
				st.firstBreach = 0
				durS := int((now - st.startedAt) / 1000)
				st.updatedAt = now
				events = append(events, e.mk(r, key, id, model.ACleared, v, th, now, durS, store))
			}
		}
	}
	// 事件环 + 落盘
	for _, ev := range events {
		e.recent = append(e.recent, ev)
	}
	if len(e.recent) > 200 {
		e.recent = e.recent[len(e.recent)-200:]
	}
	return events
}

func (e *Engine) mk(r Rule, key, id, stateStr string, v, th float64, now int64, durS int, store *model.Store) model.Alert {
	a := model.Alert{
		ID: id, MetricKey: key, Level: r.Level, State: stateStr,
		Value: v, Threshold: th, Unit: unitOf(store, key),
		DurationS: durS, Muted: e.muted[id],
		StartedAt: now - int64(durS)*1000, UpdatedAt: now,
		Message: renderMsg(r, key, v, th, durS, stateStr),
	}
	return a
}

func unitOf(store *model.Store, key string) string {
	if store == nil {
		return ""
	}
	for _, s := range store.Latest([]string{key}) {
		return s.Unit
	}
	return ""
}

func renderMsg(r Rule, key string, v, th float64, durS int, stateStr string) string {
	tpl := r.HumanReason
	if tpl == "" {
		tpl = "{key} 当前 {v}，阈值 {th}"
	}
	s := strings.NewReplacer(
		"{key}", key, "{v}", fmt.Sprintf("%.1f", v), "{th}", fmt.Sprintf("%.1f", th),
		"{unit}", "", "{dur}", fmt.Sprintf("%d", durS),
	).Replace(tpl)
	if stateStr == model.ACleared {
		s = "已恢复 · " + s // 恢复事件不能沿用「超过阈值」的措辞
	}
	if durS > 0 {
		s += fmt.Sprintf("（已持续 %ds）", durS)
	}
	if r.HumanTip != "" {
		s += " · " + r.HumanTip
	}
	return s
}

func meanStd(pts []model.Point) (mean, sd float64) {
	if len(pts) == 0 {
		return 0, 0
	}
	var sum float64
	for _, p := range pts {
		sum += p.Avg
	}
	mean = sum / float64(len(pts))
	var acc float64
	for _, p := range pts {
		acc += (p.Avg - mean) * (p.Avg - mean)
	}
	sd = math.Sqrt(acc / float64(len(pts)))
	return
}

// Active 当前活动告警（按等级与持续时间排序）。
func (e *Engine) Active() []model.Alert {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []model.Alert{}
	for id, st := range e.states {
		if !st.active {
			continue
		}
		r := e.ruleFor(id)
		k := keyOf(id)
		out = append(out, e.mk(r, k, id, model.AActive, st.lastValue, st.lastTh, st.updatedAt,
			int((st.updatedAt-st.startedAt)/1000), nil))
	}
	sort.Slice(out, func(i, j int) bool {
		lv := func(a model.Alert) int {
			switch a.Level {
			case model.LCritical:
				return 0
			case model.LWarn:
				return 1
			}
			return 2
		}
		if lv(out[i]) != lv(out[j]) {
			return lv(out[i]) < lv(out[j])
		}
		return out[i].DurationS > out[j].DurationS
	})
	return out
}

// Recent 最近事件（含 cleared）。
func (e *Engine) Recent(limit int) []model.Alert {
	e.mu.Lock()
	defer e.mu.Unlock()
	if limit <= 0 || limit > len(e.recent) {
		limit = len(e.recent)
	}
	out := make([]model.Alert, limit)
	copy(out, e.recent[len(e.recent)-limit:])
	return out
}

func (e *Engine) ruleFor(id string) Rule {
	key, op, ths, lvl, sig := splitID(id)
	for _, r := range e.rules {
		if r.Op == op && fmt.Sprintf("%g", r.Threshold) == ths && r.Level == lvl &&
			fmt.Sprintf("b%g", r.Sigma) == sig && matches(r.Key, key) {
			return r
		}
	}
	return Rule{Key: key, Op: op, Level: lvl}
}

func splitID(id string) (key, op, th, lvl, sig string) {
	parts := strings.Split(id, "|")
	if len(parts) >= 5 {
		return parts[0], parts[1], parts[2], parts[3], parts[4]
	}
	return id, "gt", "0", model.LWarn, "b0"
}

func keyOf(id string) string { k, _, _, _, _ := splitID(id); return k }

// Mute 静音/取消静音（持久化）。
func (e *Engine) Mute(id string, on bool) {
	e.mu.Lock()
	if on {
		e.muted[id] = true
	} else {
		delete(e.muted, id)
	}
	for i := range e.recent {
		if e.recent[i].ID == id {
			e.recent[i].Muted = on
		}
	}
	e.mu.Unlock()
	e.Flush(e.stateDir)
}

func (e *Engine) MutedSet() map[string]bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[string]bool{}
	for k, v := range e.muted {
		out[k] = v
	}
	return out
}

// Flush 落盘静音状态与最近事件（<stateDir>/alerts-state.json、alerts.jsonl）。
func (e *Engine) Flush(stateDir string) {
	if stateDir != "" {
		e.stateDir = stateDir
	}
	if e.stateDir == "" {
		return
	}
	e.mu.Lock()
	m := map[string]bool{}
	for k, v := range e.muted {
		m[k] = v
	}
	rec := map[string]any{"muted": m, "recent": e.recent}
	e.mu.Unlock()
	os.MkdirAll(e.stateDir, 0o755)
	if b, err := json.MarshalIndent(rec, "", "  "); err == nil {
		os.WriteFile(filepath.Join(e.stateDir, "alerts-state.json"), b, 0o644)
	}
}

// Load 读取静音状态与事件历史。
func (e *Engine) Load() {
	if e.stateDir == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(e.stateDir, "alerts-state.json"))
	if err != nil {
		return
	}
	var rec struct {
		Muted  map[string]bool `json:"muted"`
		Recent []model.Alert   `json:"recent"`
	}
	if json.Unmarshal(b, &rec) == nil {
		e.muted = rec.Muted
		if len(rec.Recent) > 0 {
			e.recent = rec.Recent
			if len(e.recent) > 200 {
				e.recent = e.recent[len(e.recent)-200:]
			}
		}
	}
}

// Stats 概览（agent 快照 alerts 段用）。
func (e *Engine) Stats() map[string]any {
	act := e.Active()
	levels := map[string]int{}
	for _, a := range act {
		levels[a.Level]++
	}
	return map[string]any{"active": len(act), "byLevel": levels,
		"recent": len(e.Recent(200)), "rules": len(e.rules),
		"muted": len(e.MutedSet()), "top": e.Recent(0)}
}

// ParseRules 解析 -alerts 指向的 JSON（数组，可覆盖内置：同 key+op+level 视为替换）。
func ParseRules(path string) ([]Rule, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rs []Rule
	if err := json.Unmarshal(b, &rs); err != nil {
		return nil, err
	}
	return rs, nil
}

// Merge 用外部规则覆盖内置（同 key+op+level+sigma 替换），其余追加。
func Merge(base, extra []Rule) []Rule {
	out := make([]Rule, 0, len(base)+len(extra))
	used := map[string]bool{}
	for _, r := range extra {
		out = append(out, r)
		for _, b := range base {
			if b.Key == r.Key && b.Op == r.Op && b.Level == r.Level && b.Sigma == r.Sigma {
				used[idOf(b)] = true
			}
		}
	}
	for _, b := range base {
		if !used[idOf(b)] {
			out = append(out, b)
		}
	}
	return out
}

func idOf(r Rule) string {
	return r.Key + "|" + r.Op + "|" + fmt.Sprintf("%g", r.Threshold) + "|" + r.Level + fmt.Sprintf("|b%g", r.Sigma)
}
