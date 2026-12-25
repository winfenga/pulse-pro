package main

// M10 本地壳（SRS I.9「Windows WebView2 / Linux WebKitGTK 本地壳多视图模式」+ 附录 H / I.8）。
//
//	pulsed -shell：原生窗口承载 embed Web UI 的「多视图模式」。
//	引擎：Windows = WebView2（纯 syscall + embed WebView2Loader.dll，M8 托盘手法，坑 27/28）；
//	      Linux   = WebKitGTK（cgo，WSLg 可显示；WSL 缺 dev 包 → apt libwebkit2gtk-4.1-dev，坑 31）。
//	引擎缺失如实降级（H.6 口径，不造假）：横幅 + 回落默认浏览器（ShellExecuteW / xdg-open）+ snapshot 链路照旧。
//
// 多视图 = 工作区模板（I.9：监控墙/值班墙/家庭实验室/大屏）：
//
//	每模板 = 布局 JSON + theme + fx/大屏深链组合（复用现有 layouts 与深链，B.6/G.1/4.x）。
//	壳级视图切换：菜单（Win32 / GTK menubar）或 -shell-demo 周期切换；每次切换走 postMessage 通道。
//
// postMessage 联动（H.6 / I.6；SRS-CHECK「postMessage ❌ 待 M10」→ M10）：
//
//	壳→web：{cmd:"shell.view",template,layout,theme,fx,bigscreen} 切视图
//	        {cmd:"shell.vis",visible} 可见性护栏（窗口隐藏 → web 暂停动效，与 F.4/N19 协调）
//	        {cmd:"shell.fx",level} 壳级 fps 护栏降级指令（连续 <24fps → off）
//	web→壳：{cmd:"shell.hello",view,ua} 启动回报
//	        {cmd:"shell.status",view,fps,degraded} 每 2s 状态（壳更新标题 + 护栏判定）
//	        {cmd:"shell.ack",template,applied} / {cmd:"shell.vis.ack",visible} 确认
//
// 证据面：壳日志（log + svcLog <dataDir>/pulse-svc.log）记双向消息；web 端 #shell-strip 显示通道状态。

import (
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"
)

// shellTmpl 工作区模板（I.9）：布局 JSON + theme + fx/大屏深链组合。
type shellTmpl struct {
	ID        string // 模板 id（-shell-template / 菜单）
	Name      string // 中文名（菜单显示）
	Layout    string // 布局（内嵌 layouts/<file>.json；大屏复用现有 bigscreen-layout.json）
	Theme     string // light | dark（B.1 亮色默认基线口径）
	FX        string // off | subtle | cinematic（F.4 档位）
	Bigscreen bool   // 大屏深链 ?bigscreen=1（FX-16/17，4.7）
	Desc      string
}

// shellTemplates 四模板（I.9：监控墙/值班墙/家庭实验室/大屏）。
var shellTemplates = []shellTmpl{
	{ID: "monitor-wall", Name: "监控墙", Layout: "layouts/tpl-monitor-wall.json", Theme: "light", FX: "subtle",
		Desc: "原生 KPI/曲线/热力/进程表 + 同源自检 iframe（I.5 混排）"},
	{ID: "duty-wall", Name: "值班墙", Layout: "layouts/tpl-duty-wall.json", Theme: "dark", FX: "subtle",
		Desc: "功耗/告警 + Grafana/CI 嵌入（I.5 样例；离线探测超时如实降级 H.6）"},
	{ID: "home-lab", Name: "家庭实验室", Layout: "layouts/tpl-home-lab.json", Theme: "dark", FX: "off",
		Desc: "HA/Proxmox/路由器/摄像头 + Pulse（H.2 场景）"},
	{ID: "bigscreen", Name: "大屏", Layout: "layouts/bigscreen-layout.json", Theme: "dark", FX: "cinematic", Bigscreen: true,
		Desc: "复用现有大屏布局 + FX-16/17 翻页/屏保（F.3；I.9）"},
}

func shellTmplByID(id string) *shellTmpl {
	for i := range shellTemplates {
		if shellTemplates[i].ID == id {
			return &shellTemplates[i]
		}
	}
	return nil
}

// shellViewURL 模板 → 深链（布局 JSON + theme + fx/大屏；复用现有深链，B.6/G.1）。
// base 形如 http://localhost:8420/?token=…（已带 query 时以 & 追加）。
func shellViewURL(base string, t shellTmpl) string {
	u := base
	if strings.Contains(u, "?") {
		u += "&"
	} else {
		u += "?"
	}
	u += "edit=1&layout=" + url.QueryEscape(t.Layout) + "&theme=" + t.Theme + "&fx=" + t.FX + "&shell-template=" + t.ID
	if t.Bigscreen {
		u += "&bigscreen=1"
	}
	return u
}

// shellConfig 壳启动配置（main 组装；平台实现消费）。
type shellConfig struct {
	base    string // 目标地址 http://localhost:<port>/?token=…（-shell-url 可覆盖 → 探针已有实例）
	tmplID  string // 初始模板（-shell-template）
	engine  string // auto | webview | browser（browser = 如实降级默认浏览器，H.6）
	demo    bool   // -shell-demo：周期切模板 + 双向消息证据日志
	dataDir string
	exit    func() // 采集循环 cancel（窗口关闭 → 退出整个 pulsed）
}

// shellHost 平台壳回调（web 消息到达时平台代码调用；日志/标题统一走这里）。
type shellHost interface {
	SendView(t shellTmpl, u string) // 壳→web shell.view（+ Navigate 兜底）
	SendVis(visible bool)           // 壳→web shell.vis
	SendFX(level string)            // 壳→web shell.fx（护栏降级）
	Logf(format string, v ...any)   // 证据日志（log + svcLog）
	SetTitle(text string)           // 窗口标题 = 通道证据（模板 · fps）
}

// shellState 壳侧共享状态：fps 护栏（I.9 性能护栏，与 web F.4/N19 协调）+ 当前模板。
type shellState struct {
	h            shellHost
	tmpl         *shellTmpl
	lowFpsStreak int  // 连续 <24fps 采样数
	fxDowngraded bool // 已发过 shell.fx off（只发一次，不反复抖）
	visHidden    bool
}

// onStatus web→壳 shell.status：更新标题（模板 · fps）+ fps 护栏判定。
func (s *shellState) onStatus(fps float64, degraded bool) {
	if s.tmpl != nil {
		s.h.SetTitle(fmt.Sprintf("Pulse Pro Shell · %s · %.0ffps%s", s.tmpl.Name, fps, guardTag(s)))
	}
	if fps > 0 && fps < 24 {
		s.lowFpsStreak++
	} else {
		s.lowFpsStreak = 0
	}
	// 护栏：连续 3 拍 <24fps → 壳下发 shell.fx off（web F.4 亦自降级；壳级再兜一层，I.9）
	if s.lowFpsStreak >= 3 && !s.fxDowngraded {
		s.fxDowngraded = true
		s.h.Logf("guardrail: fps %.0f <24 x%d → shell.fx off（I.9 性能护栏）", fps, s.lowFpsStreak)
		s.h.SendFX("off")
	}
}

func guardTag(s *shellState) string {
	if s.fxDowngraded {
		return " · 护栏降级"
	}
	if s.visHidden {
		return " · 隐藏暂停"
	}
	return ""
}

// onVisibility 壳级可见性护栏（I.9）：窗口隐藏 → web 暂停动效（shell.vis）+ 日志。
func (s *shellState) onVisibility(visible bool) {
	if s.visHidden == !visible {
		return
	}
	s.visHidden = !visible
	s.h.Logf("visibility: visible=%v → shell.vis（I.9 护栏；web F.4 协调）", visible)
	s.h.SendVis(visible)
}

// applyTemplate 切视图：置当前模板 + 壳→web shell.view（平台实现 SendView 同时 Navigate 兜底）。
func (s *shellState) applyTemplate(t shellTmpl, base string) {
	s.tmpl = &t
	s.fxDowngraded = false
	s.lowFpsStreak = 0
	u := shellViewURL(base, t)
	s.h.Logf("template: %s(%s) → view url=%s", t.ID, t.Name, u)
	s.h.SendView(t, u)
}

// shellDemoLoop -shell-demo：每 8s 切下一个模板（证据：双向消息 + 截图机位周期覆盖）。
func shellDemoLoop(st *shellState, base string, stop <-chan struct{}) {
	ids := make([]string, 0, len(shellTemplates))
	for _, t := range shellTemplates {
		ids = append(ids, t.ID)
	}
	for i, id := range ids {
		t := shellTmplByID(id)
		if t == nil {
			continue
		}
		st.applyTemplate(*t, base)
		select {
		case <-stop:
			return
		case <-time.After(8 * time.Second):
			_ = i
		}
	}
	log.Printf("shell demo: cycle done (%d templates)", len(ids))
}
