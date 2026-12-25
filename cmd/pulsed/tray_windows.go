//go:build windows

package main

// 系统托盘（M8 / SRS 2.8「托盘常驻迷你曲线」/ E.4）。纯 syscall（user32/shell32/gdi32），零依赖。
// -tray：隐藏消息窗 + Shell_NotifyIcon；图标 = 16×16 DIB 手绘 CPU 迷你曲线（每 5s 重绘 MODIFY）；
// 右键菜单：打开 Web（ShellExecuteW）/ 退出（cancel 采集循环）。

import (
	"fmt"
	"log"
	"syscall"
	"time"
	"unsafe"

	"pulsepro/internal/model"
)

const (
	wmCommand    = 0x0111
	wmClose      = 0x0010
	wmDestroy    = 0x0002
	wmTrayIcon   = 0x8001 // WM_APP + 1
	wmRButtonUp  = 0x0205
	wmLButtonUp  = 0x0202
	nimAdd       = 0
	nimModify    = 1
	nimDelete    = 2
	mfString     = 0x0
	swShowNormal = 1
)

var (
	moduser32   = syscall.NewLazyDLL("user32.dll")
	modshell32  = syscall.NewLazyDLL("shell32.dll")
	modgdi32    = syscall.NewLazyDLL("gdi32.dll")
	modkernel32 = syscall.NewLazyDLL("kernel32.dll")

	procRegisterClassEx = moduser32.NewProc("RegisterClassExW")
	procCreateWindowEx  = moduser32.NewProc("CreateWindowExW")
	procDefWindowProc   = moduser32.NewProc("DefWindowProcW")
	procGetMessage      = moduser32.NewProc("GetMessageW")
	procTranslateMsg    = moduser32.NewProc("TranslateMessage")
	procDispatchMsg     = moduser32.NewProc("DispatchMessageW")
	procPostMessage     = moduser32.NewProc("PostMessageW")
	procPostQuitMsg     = moduser32.NewProc("PostQuitMessage")
	procDestroyWindow   = moduser32.NewProc("DestroyWindow")
	procShellNotify     = modshell32.NewProc("Shell_NotifyIconW")
	procCreatePopupMenu = moduser32.NewProc("CreatePopupMenu")
	procAppendMenu      = moduser32.NewProc("AppendMenuW")
	procTrackPopupMenu  = moduser32.NewProc("TrackPopupMenu")
	procDestroyMenu     = moduser32.NewProc("DestroyMenu")
	procGetCursorPos    = moduser32.NewProc("GetCursorPos")
	procSetForeground   = moduser32.NewProc("SetForegroundWindow")
	procCreateIconInd   = moduser32.NewProc("CreateIconIndirect")
	procGetModuleHandle = modkernel32.NewProc("GetModuleHandleW")

	procShellExecute = modshell32.NewProc("ShellExecuteW")

	procGetDC        = moduser32.NewProc("GetDC")
	procReleaseDC    = moduser32.NewProc("ReleaseDC")
	procCreateCompDC = modgdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSec = modgdi32.NewProc("CreateDIBSection")
	procDeleteDC     = modgdi32.NewProc("DeleteDC")
	procDeleteObject = modgdi32.NewProc("DeleteObject")
)

// WNDCLASSEXW / MSG / POINT / NOTIFYICONDATAW / ICONINFO / DIB 结构（x64 布局）。
type wndclassexw struct {
	cbSize     uint32
	style      uint32
	wndproc    uintptr
	cbClsExtra int32
	cbWndExtra int32
	hInstance  uintptr
	hIcon      uintptr
	hCursor    uintptr
	hbrBackgnd uintptr
	lpszMenu   uintptr
	lpszClass  uintptr
	hIconSm    uintptr
}

type msgT struct {
	hwnd   uintptr
	msg    uint32
	_      uint32
	wParam uintptr
	lParam uintptr
}

type pointT struct{ x, y int32 }

type nidT struct {
	cbSize      uint32
	_           uint32
	hWnd        uintptr
	uID         uint32
	uFlags      uint32
	uCallback   uint32
	hIcon       uintptr
	szTip       [128]uint16
	dwState     uint32
	dwStateMask uint32
	szInfo      [256]uint16
	uTimeout    uint32
	szTitle     [64]uint16
	dwInfoFlags uint32
	guidItem    [4]uint32
	hBalloon    uintptr
}

type iconInfoT struct {
	fIcon   int32
	xCursor int32
	yCursor int32
	_       int32
	hMask   uintptr
	hColor  uintptr
}

type bitmapinfoheader struct {
	biSize        uint32
	biWidth       int32
	biHeight      int32
	biPlanes      uint16
	biBitCount    uint16
	biCompression uint32
	biSizeImage   uint32
	biXPels       int32
	biYPels       int32
	biClrUsed     uint32
	biClrImp      uint32
}

type bitmapinfo struct {
	hdr bitmapinfoheader
}

var (
	trayURL  string
	trayExit func()
	trayHwnd uintptr
	trayNid  nidT
)

// cpuSeries 最近 16s 的 CPU 占用序列（托盘迷你曲线数据源；不足 16 点用最新值补齐）。
func cpuSeries(store *model.Store) []float64 {
	now := time.Now().UnixMilli()
	pts := store.History("cpu.total.util", now-16000, now, 1000)
	out := make([]float64, 16)
	if len(pts) == 0 {
		return out
	}
	last := pts[len(pts)-1].Avg
	for i := range out {
		out[i] = last
	}
	for i, p := range pts {
		if i < 16 {
			out[16-len(pts)+i] = p.Avg
		}
	}
	return out
}

// setTip 托盘提示文本（含最新 CPU 占用）。
func setTip(n *nidT, cpu []float64) {
	last := 0.0
	if len(cpu) > 0 {
		last = cpu[len(cpu)-1]
	}
	s := fmt.Sprintf("Pulse Pro · CPU %.1f%%", last)
	r := []rune(s)
	if len(r) > 127 {
		r = r[:127]
	}
	for i, c := range r {
		n.szTip[i] = uint16(c)
	}
	n.szTip[len(r)] = 0
}

// makeTrayIcon 16×16 32bpp DIB 手绘：深底（B.1 #0A0E1A）+ CPU 折线（#1677FF），CreateIconIndirect 成 HICON。
func makeTrayIcon(cpu []float64) uintptr {
	hdcScreen, _, _ := procGetDC.Call(0)
	hdc, _, _ := procCreateCompDC.Call(hdcScreen)
	var bmi bitmapinfo
	bmi.hdr.biSize = uint32(unsafe.Sizeof(bmi.hdr))
	bmi.hdr.biWidth = 16
	bmi.hdr.biHeight = 16 // 32bpp 带 alpha 单份图（hMask=NULL 时 alpha 接管；biHeight=32 会被当 XOR+AND 双份）
	bmi.hdr.biPlanes = 1
	bmi.hdr.biBitCount = 32
	bits := make([]byte, 16*16*4)
	setPix := func(x, rowFromBottom int, r, g, b byte) {
		off := rowFromBottom*64 + x*4
		bits[off] = b
		bits[off+1] = g
		bits[off+2] = r
		bits[off+3] = 0xFF
	}
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			setPix(x, y, 0x0A, 0x0E, 0x1A) // 背景
		}
	}
	for x := 0; x < 16 && x < len(cpu); x++ {
		v := cpu[x]
		if v < 0 {
			v = 0
		}
		if v > 100 {
			v = 100
		}
		row := 15 - int(v/100*13) // 1..15 行内
		if row < 1 {
			row = 1
		}
		setPix(x, row, 0x16, 0x77, 0xFF)
		setPix(x, row-1, 0x16, 0x77, 0xFF)
	}
	hbm, _, _ := procCreateDIBSec.Call(hdc, uintptr(unsafe.Pointer(&bmi)), 0,
		uintptr(unsafe.Pointer(&bits[0])), 0, 0)
	ii := iconInfoT{fIcon: 1, hColor: hbm}
	hIcon, _, _ := procCreateIconInd.Call(uintptr(unsafe.Pointer(&ii)))
	leA := syscall.GetLastError()
	// 变体 B：带 1bpp AND mask（全 0 = 不透明）
	var mbmi bitmapinfo
	mbmi.hdr.biSize = uint32(unsafe.Sizeof(mbmi.hdr))
	mbmi.hdr.biWidth = 16
	mbmi.hdr.biHeight = 16
	mbmi.hdr.biPlanes = 1
	mbmi.hdr.biBitCount = 1
	mbmi.hdr.biClrUsed = 2
	mmask := make([]byte, 16*4) // 16 行 × 2 字节/行（1bpp 行补齐 32bit）
	iiB := iconInfoT{fIcon: 1, hMask: func() uintptr {
		h, _, _ := procCreateDIBSec.Call(hdc, uintptr(unsafe.Pointer(&mbmi)), 0,
			uintptr(unsafe.Pointer(&mmask[0])), 0, 0)
		return h
	}(), hColor: hbm}
	hIconB, _, _ := procCreateIconInd.Call(uintptr(unsafe.Pointer(&iiB)))
	leB := syscall.GetLastError()
	if debugFlag {
		log.Printf("tray icon: hbm=%d hIconA=%d (le=%v) hIconB=%d (le=%v)", hbm, hIcon, leA, hIconB, leB)
	}
	if hIcon == 0 {
		hIcon = hIconB
	}
	procDeleteObject.Call(hbm)
	procDeleteDC.Call(hdc)
	procReleaseDC.Call(0, hdcScreen)
	return hIcon
}

func showTrayMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	openTxt, _ := syscall.UTF16PtrFromString("打开 Web")
	exitTxt, _ := syscall.UTF16PtrFromString("退出")
	procAppendMenu.Call(menu, mfString, 1, uintptr(unsafe.Pointer(openTxt)))
	procAppendMenu.Call(menu, mfString, 2, uintptr(unsafe.Pointer(exitTxt)))
	procSetForeground.Call(hwnd)
	var pt pointT
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procTrackPopupMenu.Call(menu, 0x2 /*TPM_RIGHTBUTTON*/, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
	procDestroyMenu.Call(menu)
}

func wndProc(hwnd uintptr, m uint32, wp uintptr, lp uintptr) uintptr {
	switch m {
	case wmTrayIcon:
		if uint32(lp) == wmRButtonUp || uint32(lp) == wmLButtonUp {
			showTrayMenu(hwnd)
		}
		return 0
	case wmCommand:
		switch uint32(lp) & 0xFFFF {
		case 1: // 打开 Web
			urlPtr, _ := syscall.UTF16PtrFromString(trayURL)
			procShellExecute.Call(hwnd, 0, uintptr(unsafe.Pointer(urlPtr)), 0, 0, swShowNormal)
		case 2: // 退出
			if trayExit != nil {
				trayExit()
			}
			procPostMessage.Call(hwnd, wmClose, 0, 0)
		}
		return 0
	case wmDestroy:
		procShellNotify.Call(nimDelete, uintptr(unsafe.Pointer(&trayNid)))
		procPostQuitMsg.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProc.Call(hwnd, uintptr(m), wp, lp)
	return r
}

// traySupported Windows 实装托盘（M8 / SRS 2.8）。
func traySupported() bool { return true }

// startTray 托盘主流程：注册类 → 隐藏窗 → NIM_ADD → 5s 重绘曲线 → 消息泵（阻塞至退出）。
func startTray(store *model.Store, url string, exit func()) {
	trayURL, trayExit = url, exit
	hinst, _, _ := procGetModuleHandle.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("PulseProTray")
	titlePtr, _ := syscall.UTF16PtrFromString("Pulse Pro")
	var wc wndclassexw
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	wc.wndproc = syscall.NewCallback(wndProc)
	wc.hInstance = hinst
	wc.lpszClass = uintptr(unsafe.Pointer(clsName))
	procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	hwnd, _, _ := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(titlePtr)), 0, 0, 0, 0, 0, 0, 0, hinst, 0)
	trayHwnd = hwnd

	cpu := cpuSeries(store)
	trayNid.cbSize = uint32(unsafe.Sizeof(trayNid))
	trayNid.hWnd = hwnd
	trayNid.uID = 1
	trayNid.uFlags = 0x7 // NIF_MESSAGE|NIF_ICON|NIF_TIP
	trayNid.uCallback = wmTrayIcon
	trayNid.hIcon = makeTrayIcon(cpu)
	setTip(&trayNid, cpu)
	procShellNotify.Call(nimAdd, uintptr(unsafe.Pointer(&trayNid)))
	if debugFlag {
		log.Printf("tray: NIM_ADD hwnd=%d icon=%d url=%s", hwnd, trayNid.hIcon, url)
	}

	go func() { // 迷你曲线每 5s 重绘（SRS 2.8「托盘常驻迷你曲线」）
		t := time.NewTicker(5 * time.Second)
		for range t.C {
			c := cpuSeries(store)
			trayNid.uFlags = 0x7
			trayNid.hIcon = makeTrayIcon(c)
			setTip(&trayNid, c)
			procShellNotify.Call(nimModify, uintptr(unsafe.Pointer(&trayNid)))
		}
	}()

	for {
		var m msgT
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
	}
	procDestroyWindow.Call(trayHwnd)
}
