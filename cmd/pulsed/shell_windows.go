//go:build windows

package main

// M10 Windows 本地壳（SRS I.9 / H.6 / I.8）：WebView2 纯 syscall（M8 托盘手法，坑 27/28）。
//
//	WebView2Loader.dll（embed；NuGet Microsoft.Web.WebView2 1.0.4402.50，tools/m10-fetch-wv2.sh 抽取）
//	→ 运行时解出 <Temp>/pulse-wv2loader-<pid>.dll → LoadLibraryW + GetProcAddress。
//	COM 接口手写 vtable（槽位以 tools/webview2/WebView2.h SDK 1.0.4402.50 为准）：
//	  loader C API：CreateCoreWebView2EnvironmentWithOptions / GetAvailableCoreWebView2BrowserVersionString
//	  ICoreWebView2Environment::CreateCoreWebView2Controller [3]
//	  ICoreWebView2Controller::get_CoreWebView2 [25] / put_IsVisible [4] / put_Bounds [6]（RECT 按值 = 两个 64bit 寄存器）
//	  ICoreWebView2::get_Settings [3] / Navigate [5] / Reload [31] / PostWebMessageAsJson [32] / add_WebMessageReceived [34]
//	  ICoreWebView2Settings::put_IsStatusBarEnabled [10] / put_AreDevToolsEnabled [12] / put_AreDefaultContextMenusEnabled [14]
//	  ICoreWebView2WebMessageReceivedEventArgs::get_Source [3] / get_WebMessageAsJson [4]
//	  ICoreWebView2EnvironmentOptions::get/put_AdditionalBrowserArguments [3]/[4] / get_TargetCompatibleBrowserVersion [7]
//	    （TC 回 NULL 时 loader 挂起不回调 env；BSTR 必须 CoTaskMemAlloc —— loader 用 CoTaskMemFree 回收，Go 堆指针必死）
//	  探针（PULSE_WV2_PROBE=1）：add_NavigationCompleted [15] / add_ProcessFailed [25] / OpenDevToolsWindow [51]
//	窗口：RegisterClassExW + CreateWindowExW + 菜单（4 模板 + 重载 + 退出）+ 消息泵（GetMessage 循环）。
//	可见性护栏：WM_SYSCOMMAND 最小化/还原 → put_IsVisible + shell.vis（I.9）。
//	降级（H.6 口径，不造假）：-shell-engine=browser / loader 解出失败 / 无 Evergreen runtime
//	  → 横幅日志 + ShellExecuteW 默认浏览器（快照链路由 web 端照旧）。

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

//go:embed webview2loader.dll
var wv2LoaderDLL []byte

var (
	modcombase       = syscall.NewLazyDLL("combase.dll") // CoTaskMemAlloc：loader 回收 BSTR 用 CRT/COM 堆
	pCreateMenu      = moduser32.NewProc("CreateMenu")
	pSetMenu         = moduser32.NewProc("SetMenu")
	pGetClientRect   = moduser32.NewProc("GetClientRect")
	pSetWindowTextW  = moduser32.NewProc("SetWindowTextW")
	pShowWindow      = moduser32.NewProc("ShowWindow")
	pUpdateWindow    = moduser32.NewProc("UpdateWindow")
	pLoadLibraryW    = modkernel32.NewProc("LoadLibraryW")
	pGetProcAddressK = modkernel32.NewProc("GetProcAddress")
)

// Win32 消息/常量（与 tray_windows.go 共用 user32/kernel32 的 LazyProc 与 wndclassexw/msgT）。
const (
	shWmSize       = 0x0005
	shWmDestroy    = 0x0002
	shWmSysCommand = 0x0112
	shWmAppBounds  = 0x8001 // WM_APP：core 就绪后延迟 put_Bounds（避 COM 回调嵌套 cgocall）
	shScMinimize   = 0xF020
	shScRestore    = 0xF120
	shMfString     = 0x0
	shMfSeparator  = 0x00000800
	shSwShowNormal = 1
	shENoInterface = 0x80004002
	shMenuTmplBase = 1 // 菜单 id 1..4 = 四模板
	shMenuReload   = 5
	shMenuExit     = 6
)

type shellRectT struct{ Left, Top, Right, Bottom int32 }

type guidT struct {
	D1 uint32
	D2 uint16
	D3 uint16
	D4 [8]uint8
}

var (
	guidIUnknown   = guidT{0, 0, 0, [8]uint8{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	guidEnvDone    = guidT{0x4e8a3389, 0xc9d8, 0x4bd2, [8]uint8{0xb6, 0xb5, 0x12, 0x4f, 0xee, 0x6c, 0xc1, 0x4d}}
	guidCtlDone    = guidT{0x6c4819f3, 0xc9b7, 0x4260, [8]uint8{0x81, 0x27, 0xc9, 0xf5, 0xbd, 0xe7, 0xf6, 0x8c}}
	guidMsgHandler = guidT{0x57213f19, 0x00e6, 0x49fa, [8]uint8{0x8e, 0x07, 0x89, 0x8e, 0xa0, 0x1e, 0xcb, 0xd2}}
	guidEnvOpts    = guidT{0x2fde08a8, 0x1e9a, 0x4766, [8]uint8{0x8c, 0x05, 0x95, 0xa9, 0xce, 0xb9, 0xd1, 0xc5}}
	guidNavDone    = guidT{0xd33a35bf, 0x1c49, 0x4f98, [8]uint8{0x93, 0xab, 0x00, 0x6e, 0x05, 0x33, 0xfe, 0x1c}}
	guidProcFailed = guidT{0x79e0aea4, 0x990b, 0x42d9, [8]uint8{0xaa, 0x1d, 0x0f, 0xcc, 0x2e, 0x5c, 0x7f, 0x1f}}
)

// COM vtable（IUnknown 3 槽 + 各接口方法槽）；对象 = {lpVtbl}。NewCallback 常驻 → 不释放。
// 24 槽：env options 的 put_AdditionalBrowserArguments 在 [4]、loader 还会读 get_TargetCompatible/SSO 等
// [5..13]，4/12 槽数组越界读堆垃圾 → 跳飞 PC（M10 实测 0x4aa0000049a）。[5..23] 填 NULL 桩。
type comVTable [24]uintptr

type comObject struct{ vt *comVTable }

var (
	comAddRefFn = syscall.NewCallback(func(uintptr) uintptr { return 1 })
	comRelFn    = syscall.NewCallback(func(uintptr) uintptr { return 0 })
)

func makeQI(own guidT) uintptr {
	return syscall.NewCallback(func(this, riid, ppv uintptr) uintptr {
		g := (*guidT)(unsafe.Pointer(riid))
		if g == nil {
			return shENoInterface
		}
		if *g == guidIUnknown || *g == own {
			*(*uintptr)(unsafe.Pointer(ppv)) = this
			return 0
		}
		return shENoInterface
	})
}

func newComObj(own guidT, invoke uintptr) *comObject {
	return &comObject{vt: &comVTable{makeQI(own), comAddRefFn, comRelFn, invoke}}
}

// 壳全局状态（消息泵线程 + WebView2 回调共享；窗口生命周期内不释放）。
var (
	shellHwnd          uintptr
	shellCtl           uintptr
	shellPutBounds     uintptr // ctl 回调时缓存的 put_Bounds 槽（对象首 8 字节实测会被覆写）
	shellPutVis        uintptr // ctl 回调时缓存的 put_IsVisible 槽（隐藏态 put_Bounds 实测 ERROR_INVALID_STATE 0x8007139F）
	shellCore          uintptr
	shellPendingURL    string
	shellCfgG          *shellConfig
	shellStG           *shellState
	shellEnvObj        *comObject
	shellCtlObj        *comObject
	shellMsgObj        *comObject
	shellEnvOptsObj    *comObject
	shellNavObj        *comObject
	shellProcObj       *comObject
	shellOptArgs       string  // env options put_AdditionalBrowserArguments 缓存（get 时回 BSTR）
	shellProcCreateEnv uintptr // loader: CreateCoreWebView2EnvironmentWithOptions
	shellProcVerStr    uintptr // loader: GetAvailableCoreWebView2BrowserVersionString
	shellRuntimeVer    string
)

func shellLogf(format string, v ...any) {
	log.Printf("[shell] "+format, v...)
	svcLog("[shell] "+format, v...)
}

func shellU16(p uintptr) string {
	if p == 0 {
		return ""
	}
	s := (*[1 << 20]uint16)(unsafe.Pointer(p))[:]
	for i, c := range s {
		if c == 0 {
			return syscall.UTF16ToString(s[:i])
		}
	}
	return syscall.UTF16ToString(s)
}

// shellBSTR CoTaskMemAlloc 的 UTF16 BSTR：loader 会 CoTaskMemFree 回收 → Go 堆指针必死（M10 实测静默退出）。
func shellBSTR(s string) uintptr {
	u16, _ := syscall.UTF16FromString(s)
	p, _, _ := modcombase.NewProc("CoTaskMemAlloc").Call(uintptr((len(u16) + 1) * 2))
	if p == 0 {
		return 0
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(p)), len(u16)+1)
	copy(dst, u16)
	dst[len(u16)] = 0
	return p
}

// shellPost 壳→web：PostWebMessageAsJson（ICoreWebView2 vtable[32]）；core 未就绪只记日志。
func shellPost(m map[string]any) {
	b, _ := json.Marshal(m)
	if shellCore == 0 {
		shellLogf("post→web (core 未就绪，仅日志): %s", string(b))
		return
	}
	js, _ := syscall.UTF16PtrFromString(string(b))
	cvt := *(**[40]uintptr)(unsafe.Pointer(shellCore))
	syscall.SyscallN(cvt[32], shellCore, uintptr(unsafe.Pointer(js)))
	shellLogf("post→web: %s", string(b))
}

// shellNavigate core Navigate（vtable[5]）；core 未就绪记 pending（控制器创建时导航）。
func shellNavigate(u string) {
	shellPendingURL = u
	if shellCore == 0 {
		return
	}
	up, _ := syscall.UTF16PtrFromString(u)
	cvt := *(**[40]uintptr)(unsafe.Pointer(shellCore))
	hrN, _, _ := syscall.SyscallN(cvt[5], shellCore, uintptr(unsafe.Pointer(up)))
	shellLogf("navigate: %s hr=%#x", u, hrN)
}

func shellUpdateBounds() {
	if shellCtl == 0 {
		return
	}
	shellLogf("bounds: enter ctl=%#x", shellCtl)
	var rc shellRectT
	pGetClientRect.Call(shellHwnd, uintptr(unsafe.Pointer(&rc)))
	if rc.Right == 0 && rc.Bottom == 0 {
		return
	}
	if shellPutVis != 0 {
		hrV, _, _ := syscall.SyscallN(shellPutVis, shellCtl, 1) // put_IsVisible(true)
		shellLogf("put_IsVisible hr=%#x", hrV)
	}
	// RECT 按值（16B）= RDX:R8 两个寄存器（x64 Windows 调用约定，低 64bit 在前）
	lo := uintptr(uint32(rc.Left)) | uintptr(uint32(rc.Top))<<32
	hi := uintptr(uint32(rc.Right)) | uintptr(uint32(rc.Bottom))<<32
	hr, _, _ := syscall.SyscallN(shellPutBounds, shellCtl, lo, hi)
	shellLogf("put_Bounds hr=%#x rect=%dx%d", hr, rc.Right-rc.Left, rc.Bottom-rc.Top)
}

func shellSetTitle(s string) {
	if shellHwnd == 0 {
		return
	}
	p, _ := syscall.UTF16PtrFromString(s)
	pSetWindowTextW.Call(shellHwnd, uintptr(unsafe.Pointer(p)))
}

// shellOnWebMessage web→壳 分发（H.6/I.6 通道；fps 护栏与标题证据）。
func shellOnWebMessage(m map[string]any) {
	cmd, _ := m["cmd"].(string)
	switch cmd {
	case "shell.hello":
		shellLogf("web→shell hello: view=%v ua=%v", m["view"], m["ua"])
	case "shell.status":
		fps, _ := m["fps"].(float64)
		deg, _ := m["degraded"].(bool)
		shellLogf("web→shell status: fps=%.0f degraded=%v view=%v", fps, deg, m["view"])
		if shellStG != nil {
			shellStG.onStatus(fps, deg)
		}
	case "shell.ack":
		shellLogf("web→shell ack: template=%v applied=%v", m["template"], m["applied"])
	case "shell.vis.ack":
		shellLogf("web→shell vis.ack: visible=%v", m["visible"])
	default:
		shellLogf("web→shell: cmd=%s %v", cmd, m)
	}
}

func shellApplyTemplateIdx(i int) {
	if i < 0 || i >= len(shellTemplates) || shellStG == nil {
		return
	}
	shellStG.applyTemplate(shellTemplates[i], shellCfgG.base)
}

func shellWndProc(hwnd uintptr, m uint32, wp, lp uintptr) uintptr {
	switch m {
	case wmCommand:
		id := uint32(lp) & 0xFFFF
		switch {
		case id >= shMenuTmplBase && id <= shMenuTmplBase+3:
			shellApplyTemplateIdx(int(id) - shMenuTmplBase)
		case id == shMenuReload:
			shellLogf("menu: reload")
			shellNavigate(shellPendingURL)
			if shellCore != 0 {
				cvt := *(**[40]uintptr)(unsafe.Pointer(shellCore))
				syscall.SyscallN(cvt[31], shellCore) // Reload
			}
		case id == shMenuExit:
			procPostQuitMsg.Call(0)
		}
		return 0
	case shWmSize:
		shellUpdateBounds()
		return 0
	case shWmSysCommand:
		if shellStG != nil {
			sc := uint32(wp) & 0xFFF0
			if sc == shScMinimize {
				shellStG.onVisibility(false)
			} else if sc == shScRestore {
				shellStG.onVisibility(true)
			}
		}
	case shWmDestroy:
		procPostQuitMsg.Call(0)
		return 0
	case shWmAppBounds:
		shellUpdateBounds()
		return 0
	}
	r, _, _ := procDefWindowProc.Call(hwnd, uintptr(m), wp, lp)
	return r
}

// ── shellHost 实现（Windows） ──

type shellWinHost struct{}

func (shellWinHost) SendView(t shellTmpl, u string) {
	shellPost(map[string]any{"cmd": "shell.view", "template": t.ID, "layout": t.Layout,
		"theme": t.Theme, "fx": t.FX, "bigscreen": t.Bigscreen})
	shellNavigate(u) // Navigate 兜底（web 侧 PP.shellView 未就绪时）
}
func (shellWinHost) SendVis(v bool)          { shellPost(map[string]any{"cmd": "shell.vis", "visible": v}) }
func (shellWinHost) SendFX(l string)         { shellPost(map[string]any{"cmd": "shell.fx", "level": l}) }
func (shellWinHost) Logf(f string, v ...any) { shellLogf(f, v...) }
func (shellWinHost) SetTitle(s string)       { shellSetTitle(s) }

// shellBrowserFallback H.6 降级：默认浏览器承载（快照链路由 web 端照旧）。
func shellBrowserFallback(url string, reason string) {
	shellLogf("engine: browser fallback（%s）→ ShellExecuteW %s", reason, url)
	up, _ := syscall.UTF16PtrFromString(url)
	procShellExecute.Call(0, 0, uintptr(unsafe.Pointer(up)), 0, 0, shSwShowNormal)
}

func shellSupported() bool { return true }

func startShell(cfg *shellConfig) { startShellWin(cfg) }

// startShellWin 壳主流程：loader → runtime 探测 → 窗口+菜单 → WebView2 环境/控制器 → 消息泵。
func startShellWin(cfg *shellConfig) {
	// DPI：进程 DPI-unaware（坑 27 同机 125%）× WebView2 per-monitor DPI v2 → 退化 scale →
	// GPU 进程死 → 控制器 COM 全回 ERROR_INVALID_STATE 0x8007139F、webview 空白（Wails #5732 同症）。
	// 建窗前切 PER_MONITOR_AWARE_V2。
	procDpiCtx := moduser32.NewProc("SetProcessDpiAwarenessContext")
	hrDpi, _, _ := procDpiCtx.Call(^uintptr(3)) /*DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4*/
	shellLogf("dpi: SetProcessDpiAwarenessContext hr=%#x", hrDpi)

	shellCfgG = cfg
	// STA apartment + 窗口 + 消息泵必须同一 OS 线程：Go 调度器会在阻塞 syscall 后
	// 把 goroutine 迁到别的 M → CoInit/窗口/COM 跨线程 → CO_E_NOTINITIALIZED / AV / 卡死
	// （M10 实测非确定性三症状同根；坑：M10）。
	runtime.LockOSThread()
	// WebView2 要求 STA：CreateCoreWebView2EnvironmentWithOptions 在缺 COM 初始化的线程上
	// 回 hr=0x800401f0（E_NOTINITIALIZED）；go 调度落点不定 → 非确定性（坑：M10 实测）。
	modole32 := syscall.NewLazyDLL("ole32.dll")
	procCoInit := modole32.NewProc("CoInitializeEx")
	hrInit, _, _ := procCoInit.Call(0, 2) /*COINIT_APARTMENTTHREADED*/
	modkernel32x := syscall.NewLazyDLL("kernel32.dll")
	procTid := modkernel32x.NewProc("GetCurrentThreadId")
	tid1, _, _ := procTid.Call()
	shellLogf("com: CoInitializeEx hr=%#x tid=%d", hrInit, tid1)
	st := &shellState{h: shellWinHost{}, tmpl: shellTmplByID(cfg.tmplID)}
	if st.tmpl == nil {
		st.tmpl = &shellTemplates[0]
	}
	shellStG = st
	url0 := shellViewURL(cfg.base, *st.tmpl)
	shellLogf("start: base=%s template=%s engine=%s demo=%v", cfg.base, st.tmpl.ID, cfg.engine, cfg.demo)

	// H.6 降级：显式 browser
	if cfg.engine == "browser" {
		shellBrowserFallback(url0, "-shell-engine=browser")
		return
	}
	// loader 解出 + 加载（单二进制口径：embed → Temp → LoadLibraryW）
	loaderPath := filepath.Join(os.TempDir(), fmt.Sprintf("pulse-wv2loader-%d.dll", os.Getpid()))
	if err := os.WriteFile(loaderPath, wv2LoaderDLL, 0o644); err != nil {
		shellBrowserFallback(url0, "loader 解出失败: "+err.Error())
		return
	}
	lp, _ := syscall.UTF16PtrFromString(loaderPath)
	hlib, _, le := pLoadLibraryW.Call(uintptr(unsafe.Pointer(lp)))
	if hlib == 0 {
		shellBrowserFallback(url0, fmt.Sprintf("LoadLibraryW(%s) 失败 le=%v", loaderPath, le))
		return
	}
	// GetProcAddress 名恒为 ANSI（LPCSTR）→ UTF16 会在首个 \0 截断（坑：名字变 "C"）。
	nameA := append([]byte("CreateCoreWebView2EnvironmentWithOptions"), 0)
	shellProcCreateEnv, _, _ := pGetProcAddressK.Call(hlib, uintptr(unsafe.Pointer(&nameA[0])))
	nameV := append([]byte("GetAvailableCoreWebView2BrowserVersionString"), 0)
	shellProcVerStr, _, _ := pGetProcAddressK.Call(hlib, uintptr(unsafe.Pointer(&nameV[0])))
	if shellProcCreateEnv == 0 {
		shellBrowserFallback(url0, "loader 导出 CreateCoreWebView2EnvironmentWithOptions 缺失")
		return
	}
	// Evergreen runtime 探测（Edge 常驻；本机 Edge 159 → runtime 159.0.4402.x，坑 4 同机）
	if shellProcVerStr != 0 {
		var vp uintptr
		syscall.SyscallN(shellProcVerStr, 0, uintptr(unsafe.Pointer(&vp)))
		shellRuntimeVer = shellU16(vp)
	}
	shellLogf("engine: WebView2 runtime=%q loader=%s", shellRuntimeVer, loaderPath)
	if shellRuntimeVer == "" {
		shellBrowserFallback(url0, "无 Evergreen runtime（版本串为空）")
		return
	}

	// 窗口 + 菜单（4 模板 + 分隔 + 重载 + 退出）
	hinst, _, _ := procGetModuleHandle.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("PulseProShell")
	titlePtr, _ := syscall.UTF16PtrFromString("Pulse Pro Shell · " + st.tmpl.Name)
	var wc wndclassexw
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	wc.wndproc = syscall.NewCallback(shellWndProc)
	wc.hInstance = hinst
	wc.lpszClass = uintptr(unsafe.Pointer(clsName))
	procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	shellLogf("step: class registered")
	hwnd, _, _ := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(titlePtr)), 0x00CF0000, /*WS_OVERLAPPEDWINDOW*/
		0, 0, 1600, 1000, 0, 0, hinst, 0)
	shellHwnd = hwnd
	shellLogf("step: window created hwnd=%#x", hwnd)
	menu, _, _ := pCreateMenu.Call()
	shellLogf("step: menu created")
	for i, t := range shellTemplates {
		txt, _ := syscall.UTF16PtrFromString(fmt.Sprintf("%d. %s（%s）", i+1, t.Name, t.ID))
		procAppendMenu.Call(menu, shMfString, uintptr(shMenuTmplBase+i), uintptr(unsafe.Pointer(txt)))
	}
	shellLogf("step: menu items appended")
	sepTxt, _ := syscall.UTF16PtrFromString("────────")
	procAppendMenu.Call(menu, shMfSeparator, 0, uintptr(unsafe.Pointer(sepTxt)))
	rtxt, _ := syscall.UTF16PtrFromString("重载（Navigate 兜底）")
	procAppendMenu.Call(menu, shMfString, shMenuReload, uintptr(unsafe.Pointer(rtxt)))
	etxt, _ := syscall.UTF16PtrFromString("退出")
	procAppendMenu.Call(menu, shMfString, shMenuExit, uintptr(unsafe.Pointer(etxt)))
	pSetMenu.Call(hwnd, menu)
	shellLogf("step: menu set")
	pShowWindow.Call(hwnd, shSwShowNormal)
	pUpdateWindow.Call(hwnd)
	procSetForeground.Call(hwnd)
	shellLogf("step: menu shown")

	// COM 回调对象（常驻）：env 完成 → 建控制器 → 取 core → 设置/事件/边界/导航。
	// web→壳 消息处理器（先建，add_WebMessageReceived 引用）。
	shellMsgObj = newComObj(guidMsgHandler, syscall.NewCallback(func(_, _, args uintptr) uintptr {
		avt := *(**[8]uintptr)(unsafe.Pointer(args))
		var src, js uintptr
		syscall.SyscallN(avt[3], args, uintptr(unsafe.Pointer(&src))) // get_Source（origin 校验证据，H.5）
		syscall.SyscallN(avt[4], args, uintptr(unsafe.Pointer(&js)))  // get_WebMessageAsJson
		s := shellU16(js)
		var m map[string]any
		if json.Unmarshal([]byte(s), &m) == nil {
			shellOnWebMessage(m)
		} else {
			shellLogf("web→shell (raw, src=%s): %s", shellU16(src), s)
		}
		return 0
	}))
	shellLogf("step: com msg obj")
	shellEnvObj = newComObj(guidEnvDone, syscall.NewCallback(func(_, hr, env uintptr) uintptr {
		tidE, _, _ := procTid.Call()
		shellLogf("env: handler tid=%d hr=%#x", tidE, hr)
		if hr != 0 || env == 0 {
			shellLogf("env: CreateCoreWebView2Environment failed hr=%#x", hr)
			return 0
		}
		evt := *(**[8]uintptr)(unsafe.Pointer(env))
		shellLogf("env: created（runtime=%s）", shellRuntimeVer)
		syscall.SyscallN(evt[3], env, shellHwnd, uintptr(unsafe.Pointer(shellCtlObj))) // CreateCoreWebView2Controller
		return 0
	}))
	shellLogf("step: com env obj")
	shellCtlObj = newComObj(guidCtlDone, syscall.NewCallback(func(_, hr, ctl uintptr) uintptr {
		if hr != 0 || ctl == 0 {
			shellLogf("ctl: CreateCoreWebView2Controller failed hr=%#x", hr)
			return 0
		}
		shellCtl = ctl
		ctvt := *(**[32]uintptr)(unsafe.Pointer(ctl))
		var core uintptr
		syscall.SyscallN(ctvt[25], ctl, uintptr(unsafe.Pointer(&core))) // get_CoreWebView2
		shellCore = core
		shellPutBounds = ctvt[6] // 缓存：WM_APP 时 *(ctl) 首 8 字节已被覆写（实测 0xffadeeffffffffff）
		shellPutVis = ctvt[4]    // put_IsVisible
		shellLogf("ctl: ctl=%#x vt=%#x", ctl, uintptr(unsafe.Pointer(ctvt)))
		shellLogf("ctl: created core=%d", core)
		// 设置：状态栏/开发者工具/默认右键菜单关闭
		var settings uintptr
		cvt := *(**[40]uintptr)(unsafe.Pointer(core))
		syscall.SyscallN(cvt[3], core, uintptr(unsafe.Pointer(&settings)))
		if settings != 0 {
			svt := *(**[16]uintptr)(unsafe.Pointer(settings))
			syscall.SyscallN(svt[10], settings, 0)
			syscall.SyscallN(svt[12], settings, 0)
			syscall.SyscallN(svt[14], settings, 0)
		}
		// web→壳 通道：add_WebMessageReceived
		var token int64
		hrAdd, _, _ := syscall.SyscallN(cvt[34], core, uintptr(unsafe.Pointer(shellMsgObj)), uintptr(unsafe.Pointer(&token)))
		shellLogf("add_WebMessageReceived hr=%#x token=%d", hrAdd, token)
		// 探针：NavigationCompleted[15] / ProcessFailed[25] → 区分「页面加载坏」vs「renderer 死」
		shellNavObj = newComObj(guidNavDone, syscall.NewCallback(func(_, _, _ uintptr) uintptr {
			shellLogf("nav: NavigationCompleted")
			return 0
		}))
		hrNav, _, _ := syscall.SyscallN(cvt[15], core, uintptr(unsafe.Pointer(shellNavObj)), uintptr(unsafe.Pointer(&token)))
		shellLogf("add_NavigationCompleted hr=%#x token=%d", hrNav, token)
		shellProcObj = newComObj(guidProcFailed, syscall.NewCallback(func(_, _, _ uintptr) uintptr {
			shellLogf("nav: ProcessFailed")
			return 0
		}))
		hrPf, _, _ := syscall.SyscallN(cvt[25], core, uintptr(unsafe.Pointer(shellProcObj)), uintptr(unsafe.Pointer(&token)))
		shellLogf("add_ProcessFailed hr=%#x token=%d", hrPf, token)
		// bounds 延迟到消息泵线程（COM 回调内嵌套 cgocall 调 put_Bounds 实测 AV）
		procPostMessage.Call(shellHwnd, shWmAppBounds, 0, 0)
		if shellPendingURL != "" {
			shellNavigate(shellPendingURL)
		}
		if os.Getenv("PULSE_WV2_PROBE") != "" {
			// 探针：data: URL 内联脚本 postMessage → 区分 webview 通道坏 vs 页面坏
			shellNavigate("data:text/html,<body>probe<script>window.chrome.webview.postMessage({kind:%22probe%22})</script>")
			// DevTools 独立 HWND：可见 = 引擎活；不可见 = 引擎死（区分通道坏 vs 渲染坏）
			cvt2 := *(**[60]uintptr)(unsafe.Pointer(core))
			hrDt, _, _ := syscall.SyscallN(cvt2[51], core)
			shellLogf("open_devtools hr=%#x", hrDt)
		}
		return 0
	}))
	shellLogf("step: com ctl obj")
	// 首模板：postMessage 主通道 + Navigate 兜底（core 就绪前 pending）
	st.applyTemplate(*st.tmpl, cfg.base)

	// -shell-demo：周期切模板（证据：双向消息 + 截图机位）
	demoStop := make(chan struct{})
	if cfg.demo {
		go shellDemoLoop(st, cfg.base, demoStop)
	}

	// WebView2 环境创建（回调在消息泵线程派发）
	// per-pid UDF：残留 msedgewebview2 子进程锁旧 UDF 时 env 创建回 0x800401f0（M10 实测倾向）
	udf := filepath.Join(os.TempDir(), fmt.Sprintf("pulse-wv2-udf-%d", os.Getpid()))
	os.MkdirAll(udf, 0o755)
	udfPtr, _ := syscall.UTF16PtrFromString(udf)
	// env options：--disable-gpu（VM/远程会话 GPU 进程退化 → 控制器 ERROR_INVALID_STATE 0x8007139F，Wails #5732 同症）
	// put[4] 缓存 → get[3] 回 BSTR；comVTable 12 槽保证 put 槽在界内。
	shellEnvOptsObj = newComObj(guidEnvOpts, syscall.NewCallback(func(_, ppv uintptr) uintptr {
		if shellOptArgs == "" {
			*(*uintptr)(unsafe.Pointer(ppv)) = 0
			return 0
		}
		*(*uintptr)(unsafe.Pointer(ppv)) = shellBSTR(shellOptArgs)
		return 0
	}))
	ovt := *(**[24]uintptr)(unsafe.Pointer(shellEnvOptsObj))
	ovt[4] = syscall.NewCallback(func(_, val uintptr) uintptr { // put_AdditionalBrowserArguments
		shellOptArgs = shellU16(val)
		shellLogf("envopts: put_AdditionalBrowserArguments %q", shellOptArgs)
		return 0
	})
	var optsArg uintptr
	if os.Getenv("PULSE_WV2_GPU") == "on" { // 分叉实验：off/未设 = options 全 NULL（17:27 成功口径）
		g16, _ := syscall.UTF16FromString("--disable-gpu")
		gpuArgs := append(g16, 0) // BSTR = UTF16 + NUL
		hrOA, _, _ := syscall.SyscallN(ovt[4], uintptr(unsafe.Pointer(shellEnvOptsObj)), uintptr(unsafe.Pointer(&gpuArgs[0])))
		shellLogf("envopts: put hr=%#x", hrOA)
		optsArg = uintptr(unsafe.Pointer(shellEnvOptsObj))
	}
	for i := 5; i < 24; i++ {
		// [5]/[7] = get_TargetCompatibleBrowserVersion 系：NULL 时 loader 挂起不回调 env（M10 实测
		// 只调 opt[7] 两次后停）→ 回已装 runtime 版本 BSTR。其余 NULL 桩。
		if i == 5 || i == 7 {
			ovt[i] = syscall.NewCallback(func(_, p uintptr) uintptr {
				if p != 0 {
					*(*uintptr)(unsafe.Pointer(p)) = shellBSTR(shellRuntimeVer)
				}
				return 0
			})
			continue
		}
		ovt[i] = syscall.NewCallback(func(_, p uintptr) uintptr {
			if p != 0 {
				*(*uintptr)(unsafe.Pointer(p)) = 0
			}
			return 0
		})
	}
	tid2, _, _ := procTid.Call()
	shellLogf("env: create tid=%d", tid2)
	syscall.SyscallN(shellProcCreateEnv, 0, uintptr(unsafe.Pointer(udfPtr)), optsArg, uintptr(unsafe.Pointer(shellEnvObj)))

	// 消息泵（阻塞至退出）
	for {
		var m msgT
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
	}
	procDestroyWindow.Call(shellHwnd)
	shellLogf("shell window closed")
	close(demoStop)
	if cfg.exit != nil {
		cfg.exit()
	}
}
