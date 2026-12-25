//go:build linux

package main

// M10 Linux 本地壳（SRS I.9 / H.6 / I.8）：WebKitGTK + GTK3（cgo，WSLg 可显示）。
//
//	依赖：libwebkit2gtk-4.1-dev + libgtk-3-dev（WSL 缺 → apt，坑 31；deb/rpm 声明 Depends）。
//	web→壳：WebKitUserContentManager register_script_message_handler("pulse")
//	        → JS window.webkit.messageHandlers.pulse.postMessage(json)
//	壳→web：webkit_web_view_run_javascript("window.pulseShellCommand(<json>)")
//	（Windows WebView2 走 chrome.webview.postMessage；web 端 app.js shellChannel 双引擎抽象，通道定义见 shell.go）
//	降级（H.6 口径）：-shell-engine=browser / 无 DISPLAY|WAYLAND_DISPLAY（WSLg 未起）
//	  → 横幅日志 + xdg-open 默认浏览器（快照链路由 web 端照旧）。
//	可见性护栏：window-state-event 最小化/还原 → shell.vis（I.9，与 F.4/N19 协调）。
//
// cgo 坑（tools/m10-cgotest 探针实测）：GTK_* 实例宏（GTK_WIDGET/BOX/CONTAINER/MENU_SHELL）
// 与 //go:export 函数的 C.name 引用都不可解析 → 显式类型转换 + preamble 静态 trampoline。

/*
#cgo pkg-config: webkit2gtk-4.1 gtk+-3.0
#include <gtk/gtk.h>
#include <webkit2/webkit2.h>
#include <jsc/jsc.h>

void pulseMenuActivate(GtkWidget *w, gpointer d);
void pulseDestroy(GtkWidget *w, gpointer d);
void pulseStateEvent(GtkWidget *w, GdkEventWindowState *ev, gpointer d);
void pulseScriptMessage(WebKitUserContentManager *m, WebKitJavascriptResult *r, gpointer d);
void pulseReload(GtkWidget *w, gpointer d);
void pulseExit(GtkWidget *w, gpointer d);
gboolean pulseIdleGo(gpointer d);

static void pulse_tramp_menu(GtkWidget *w, gpointer d) { pulseMenuActivate(w, d); }
static void pulse_tramp_destroy(GtkWidget *w, gpointer d) { pulseDestroy(w, d); }
static void pulse_tramp_state(GtkWidget *w, GdkEventWindowState *ev, gpointer d) { pulseStateEvent(w, ev, d); }
static void pulse_tramp_msg(WebKitUserContentManager *m, WebKitJavascriptResult *r, gpointer d) { pulseScriptMessage(m, r, d); }
static void pulse_tramp_reload(GtkWidget *w, gpointer d) { pulseReload(w, d); }
static void pulse_tramp_exit(GtkWidget *w, gpointer d) { pulseExit(w, d); }
// demo goroutine → GTK 主线程 marshaling（g_idle_add 线程安全；load_uri/run_javascript/set_title 必须主线程）。
static gboolean pulse_tramp_idle(gpointer d) { return pulseIdleGo(d); }

// 函数指针变量（cgo 映射 *[0]byte = GCallback；g_signal_connect_data 直传，零转换）。
// 必须非 static（Go 对象 .data 引用）且 weak（preamble 同时进 _cgo_.c 与 _cgo_export.c
// 两个 TU，非 weak 会 multiple definition）。
#define PULSE_CBWeak __attribute__((weak))
PULSE_CBWeak void (*g_cb_destroy)(GtkWidget *, gpointer) = pulse_tramp_destroy;
PULSE_CBWeak void (*g_cb_menu)(GtkWidget *, gpointer) = pulse_tramp_menu;
PULSE_CBWeak void (*g_cb_state)(GtkWidget *, GdkEventWindowState *, gpointer) = pulse_tramp_state;
PULSE_CBWeak void (*g_cb_msg)(WebKitUserContentManager *, WebKitJavascriptResult *, gpointer) = pulse_tramp_msg;
PULSE_CBWeak void (*g_cb_reload)(GtkWidget *, gpointer) = pulse_tramp_reload;
PULSE_CBWeak void (*g_cb_exit)(GtkWidget *, gpointer) = pulse_tramp_exit;
PULSE_CBWeak gboolean (*g_cb_idle)(gpointer) = pulse_tramp_idle;
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"unsafe"
)

var (
	shellMenuIdx [4]int // 菜单 userData：堆内 int（gpointer 零 uintptr 化）
	linuxWin     *C.GtkWindow
	linuxView    *C.WebKitWebView
	linuxCfg     *shellConfig
	linuxSt      *shellState
)

func linuxLogf(format string, v ...any) {
	log.Printf("[shell] "+format, v...)
	svcLog("[shell] "+format, v...)
}

// gw/gbox/gcont：GTK 实例指针 → 具体类型（替代不可解析的 GTK_* 宏）。
func gw(p unsafe.Pointer) *C.GtkWidget { return (*C.GtkWidget)(p) }
func gbox(p unsafe.Pointer) *C.GtkBox  { return (*C.GtkBox)(p) }
func gcont(p unsafe.Pointer) *C.GtkContainer {
	return (*C.GtkContainer)(p)
}
func gmenu(p unsafe.Pointer) *C.GtkMenuShell { return (*C.GtkMenuShell)(p) }

// gp/gcb：g_signal_connect_data 参数（tools/m10-cgotest 探针实测）：
// instance/data = gpointer（C.gpointer(uintptr)）；c_handler = GCallback = *[0]byte
// （C 函数值 unsafe.Pointer 直转；GTK_* 宏与 //export 的 C.name 直引均不可解析）。
func gp(p unsafe.Pointer) C.gpointer { return C.gpointer(unsafe.Pointer(p)) }

// ── GTK 回调（//export → preamble trampoline → g_signal_connect_data） ──

//export pulseMenuActivate
func pulseMenuActivate(w *C.GtkWidget, data unsafe.Pointer) {
	_ = w
	i := *(*int)(data)
	if linuxSt != nil && i >= 0 && i < len(shellTemplates) {
		linuxSt.applyTemplate(shellTemplates[i], linuxCfg.base)
	}
}

//export pulseDestroy
func pulseDestroy(w *C.GtkWidget, d unsafe.Pointer) {
	_ = w
	_ = d
	C.gtk_main_quit()
}

//export pulseStateEvent
func pulseStateEvent(w *C.GtkWidget, ev *C.GdkEventWindowState, d unsafe.Pointer) {
	_ = w
	_ = d
	if linuxSt == nil || ev == nil {
		return
	}
	iconified := (uint64(ev.new_window_state) & uint64(C.GDK_WINDOW_STATE_ICONIFIED)) != 0
	linuxSt.onVisibility(!iconified)
}

//export pulseScriptMessage
func pulseScriptMessage(m *C.WebKitUserContentManager, result *C.WebKitJavascriptResult, d unsafe.Pointer) {
	_ = m
	_ = d
	if result == nil {
		return
	}
	v := C.webkit_javascript_result_get_js_value(result)
	if v == nil {
		return
	}
	linuxOnWebMessageJSON(C.GoString(C.jsc_value_to_string(v)))
}

// linuxOnWebMessageJSON web→壳 分发（与 Windows shellOnWebMessage 同通道语义）。
func linuxOnWebMessageJSON(s string) {
	linuxLogf("web→shell: %s", s)
	var m map[string]any
	if json.Unmarshal([]byte(s), &m) != nil {
		return
	}
	cmd, _ := m["cmd"].(string)
	switch cmd {
	case "shell.hello":
		linuxLogf("web→shell hello: view=%v ua=%v", m["view"], m["ua"])
	case "shell.status":
		fps, _ := m["fps"].(float64)
		deg, _ := m["degraded"].(bool)
		linuxLogf("web→shell status: fps=%.0f degraded=%v view=%v", fps, deg, m["view"])
		if linuxSt != nil && linuxSt.tmpl != nil {
			linuxSt.onStatus(fps, deg)
			linuxSetTitle(fmt.Sprintf("Pulse Pro Shell · %s · %.0ffps", linuxSt.tmpl.Name, fps))
		}
	case "shell.ack":
		linuxLogf("web→shell ack: template=%v applied=%v", m["template"], m["applied"])
	case "shell.vis.ack":
		linuxLogf("web→shell vis.ack: visible=%v", m["visible"])
	}
}

func linuxSetTitle(s string) {
	if linuxWin != nil {
		cs := C.CString(s)
		defer C.free(unsafe.Pointer(cs))
		C.gtk_window_set_title(linuxWin, cs)
	}
}

// linuxPost 壳→web：run_javascript window.pulseShellCommand(<json 对象字面量>)。
func linuxPost(m map[string]any) {
	if linuxView == nil {
		linuxLogf("post→web (view 未就绪，仅日志): %v", m)
		return
	}
	b, _ := json.Marshal(m)
	script := "window.pulseShellCommand(" + string(b) + ")"
	cs := C.CString(script)
	defer C.free(unsafe.Pointer(cs))
	C.webkit_web_view_run_javascript(linuxView, cs, nil, nil, nil)
	linuxLogf("post→web: %s", string(b))
}

func linuxSendVis(v bool)  { linuxPost(map[string]any{"cmd": "shell.vis", "visible": v}) }
func linuxSendFX(l string) { linuxPost(map[string]any{"cmd": "shell.fx", "level": l}) }

func linuxSendView(t shellTmpl, u string) {
	linuxPost(map[string]any{"cmd": "shell.view", "template": t.ID, "layout": t.Layout,
		"theme": t.Theme, "fx": t.FX, "bigscreen": t.Bigscreen})
	// load_uri 兜底（web 侧 PP.shellView 未就绪时）
	cs := C.CString(u)
	defer C.free(unsafe.Pointer(cs))
	C.webkit_web_view_load_uri(linuxView, cs)
}

// linuxIdleOp：壳 goroutine（demo 循环 / 状态回调）的 GTK 操作 → g_idle_add 主线程派发。
// 对象常驻 linuxIdleKeep（GC 不跟踪 C 侧指针；壳生命周期内操作数有限）。
type linuxIdleOp struct {
	op    int // 0=view 1=vis 2=fx 3=title
	tmpl  shellTmpl
	url   string
	vis   bool
	fx    string
	title string
}

var (
	linuxIdleKeep    []*linuxIdleOp
	linuxIdleIdxKeep []*int // 堆 int 常驻（C 侧持有至回调执行；GC 不跟踪）
)

func linuxPostIdle(o *linuxIdleOp) {
	linuxIdleKeep = append(linuxIdleKeep, o)
	// cgo 指针检查：data 指向的内存不得含 Go 指针 → 传堆内 int 索引（ops 注册表持有对象）。
	idx := new(int)
	*idx = len(linuxIdleKeep) - 1
	linuxIdleIdxKeep = append(linuxIdleIdxKeep, idx)
	C.g_idle_add(C.GSourceFunc(unsafe.Pointer(C.g_cb_idle)), C.gpointer(unsafe.Pointer(idx)))
}

//export pulseIdleGo
func pulseIdleGo(d unsafe.Pointer) C.gboolean {
	o := linuxIdleKeep[*(*int)(d)]
	switch o.op {
	case 0:
		linuxSendView(o.tmpl, o.url)
	case 1:
		linuxPost(map[string]any{"cmd": "shell.vis", "visible": o.vis})
	case 2:
		linuxPost(map[string]any{"cmd": "shell.fx", "level": o.fx})
	case 3:
		linuxSetTitle(o.title)
	}
	return 0
}

// linuxBrowserFallback H.6 降级：xdg-open 默认浏览器。
func linuxBrowserFallback(url string, reason string) {
	linuxLogf("engine: browser fallback（%s）→ xdg-open %s", reason, url)
	if err := exec.Command("xdg-open", url).Start(); err != nil {
		linuxLogf("xdg-open: %v（web/快照链路照旧）", err)
	}
}

// startShellLinux 壳主流程：显示环境探测 → GTK 窗口 + 菜单 → WebKit 视图 → gtk_main。
func startShellLinux(cfg *shellConfig) {
	linuxCfg = cfg
	st := &shellState{h: linuxHostImpl{}, tmpl: shellTmplByID(cfg.tmplID)}
	if st.tmpl == nil {
		st.tmpl = &shellTemplates[0]
	}
	url0 := shellViewURL(cfg.base, *st.tmpl)
	linuxLogf("start: base=%s template=%s engine=%s demo=%v", cfg.base, st.tmpl.ID, cfg.engine, cfg.demo)

	if cfg.engine == "browser" {
		linuxBrowserFallback(url0, "-shell-engine=browser")
		return
	}
	// WSLg / 桌面环境探测（H.6 降级口径）
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		linuxBrowserFallback(url0, "无 DISPLAY/WAYLAND_DISPLAY（WSLg 未起）")
		return
	}

	C.gtk_init(nil, nil)
	linuxWin = (*C.GtkWindow)(unsafe.Pointer(C.gtk_window_new(C.GTK_WINDOW_TOPLEVEL)))
	title := C.CString("Pulse Pro Shell · " + st.tmpl.Name)
	C.gtk_window_set_title(linuxWin, title)
	C.free(unsafe.Pointer(title))
	C.gtk_window_set_default_size(linuxWin, 1600, 1000)
	cname := C.CString("destroy")
	C.g_signal_connect_data(gp(unsafe.Pointer(linuxWin)), cname,
		C.g_cb_destroy, nil, nil, 0)
	C.free(unsafe.Pointer(cname))

	// 菜单栏：4 模板（idx 0..3 经 userData 传）+ 重载 + 退出
	bar := C.gtk_menu_bar_new()
	for i, t := range shellTemplates {
		shellMenuIdx[i] = i
		lb := C.CString(fmt.Sprintf("%d. %s（%s）", i+1, t.Name, t.ID))
		item := C.gtk_menu_item_new_with_label(lb)
		C.free(unsafe.Pointer(lb))
		C.gtk_menu_shell_append(gmenu(unsafe.Pointer(bar)), gw(unsafe.Pointer(item)))
		nc := C.CString("activate")
		C.g_signal_connect_data(gp(unsafe.Pointer(item)), nc,
			C.g_cb_menu, C.gpointer(unsafe.Pointer(&shellMenuIdx[i])), nil, 0)
		C.free(unsafe.Pointer(nc))
	}
	rl := C.CString("重载（load_uri 兜底）")
	reloadItem := C.gtk_menu_item_new_with_label(rl)
	C.free(unsafe.Pointer(rl))
	C.gtk_menu_shell_append(gmenu(unsafe.Pointer(bar)), gw(unsafe.Pointer(reloadItem)))
	nc2 := C.CString("activate")
	C.g_signal_connect_data(gp(unsafe.Pointer(reloadItem)), nc2,
		C.g_cb_reload, nil, nil, 0)
	C.free(unsafe.Pointer(nc2))
	xt := C.CString("退出")
	exitItem := C.gtk_menu_item_new_with_label(xt)
	C.free(unsafe.Pointer(xt))
	C.gtk_menu_shell_append(gmenu(unsafe.Pointer(bar)), gw(unsafe.Pointer(exitItem)))
	nc3 := C.CString("activate")
	C.g_signal_connect_data(gp(unsafe.Pointer(exitItem)), nc3,
		C.g_cb_exit, nil, nil, 0)
	C.free(unsafe.Pointer(nc3))

	linuxView = (*C.WebKitWebView)(unsafe.Pointer(C.webkit_web_view_new()))
	// web→壳 通道：script message handler "pulse"
	ucm := C.webkit_web_view_get_user_content_manager(linuxView)
	hn := C.CString("pulse")
	C.webkit_user_content_manager_register_script_message_handler(ucm, hn)
	C.free(unsafe.Pointer(hn))
	sc := C.CString("script-message-received::pulse")
	C.g_signal_connect_data(gp(unsafe.Pointer(ucm)), sc,
		C.g_cb_msg, nil, nil, 0)
	C.free(unsafe.Pointer(sc))

	vbox := C.gtk_box_new(C.GTK_ORIENTATION_VERTICAL, 0)
	C.gtk_box_pack_start(gbox(unsafe.Pointer(vbox)), gw(unsafe.Pointer(bar)), C.gboolean(0), C.gboolean(0), 0)
	C.gtk_box_pack_start(gbox(unsafe.Pointer(vbox)), gw(unsafe.Pointer(linuxView)), C.gboolean(1), C.gboolean(1), 0)
	C.gtk_container_add(gcont(unsafe.Pointer(linuxWin)), gw(unsafe.Pointer(vbox)))

	// 可见性护栏（I.9）
	wsc := C.CString("window-state-event")
	C.g_signal_connect_data(gp(unsafe.Pointer(linuxWin)), wsc,
		C.g_cb_state, nil, nil, 0)
	C.free(unsafe.Pointer(wsc))

	linuxSt = st
	C.gtk_widget_show_all(gw(unsafe.Pointer(linuxWin)))

	// 首模板 + demo 周期
	st.applyTemplate(*st.tmpl, cfg.base)
	if cfg.demo {
		go shellDemoLoop(st, cfg.base, make(chan struct{}))
	}

	C.gtk_main()
	linuxLogf("shell window closed")
	if cfg.exit != nil {
		cfg.exit()
	}
}

// linuxHostImpl Linux shellHost（日志/标题/通道见上）。
type linuxHostImpl struct{}

// 全部经 idle marshaling：shellState 回调可能来自任意 goroutine（demo 循环 / web 消息）。
func (linuxHostImpl) SendView(t shellTmpl, u string) {
	linuxPostIdle(&linuxIdleOp{op: 0, tmpl: t, url: u})
}
func (linuxHostImpl) SendVis(v bool) { linuxPostIdle(&linuxIdleOp{op: 1, vis: v}) }
func (linuxHostImpl) SendFX(l string) {
	linuxPostIdle(&linuxIdleOp{op: 2, fx: l})
}
func (linuxHostImpl) Logf(f string, v ...any) { linuxLogf(f, v...) }
func (linuxHostImpl) SetTitle(s string)       { linuxPostIdle(&linuxIdleOp{op: 3, title: s}) }

//export pulseReload
func pulseReload(w *C.GtkWidget, d unsafe.Pointer) {
	_ = w
	_ = d
	if linuxSt != nil && linuxSt.tmpl != nil {
		linuxSendView(*linuxSt.tmpl, shellViewURL(linuxCfg.base, *linuxSt.tmpl))
	}
}

//export pulseExit
func pulseExit(w *C.GtkWidget, d unsafe.Pointer) {
	_ = w
	_ = d
	C.gtk_main_quit()
}

func shellSupported() bool { return true }

func startShell(cfg *shellConfig) { startShellLinux(cfg) }
