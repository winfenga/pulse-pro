//go:build windows

package provider

// D3DKMT（gdi32.dll 导出）绑定：图形适配器发现与「功耗/温度/风扇/显存频率」读数（SRS E.2 / E.8）。
// 适配器发现走 EnumDisplayMonitors + D3DKMTOpenAdapterFromHdc（每个显示器 DC 映射到一个适配器）；
// 性能数据走 D3DKMTQueryAdapterInfo(type=KMTQAITYPE_ADAPTERPERFDATA=62)。
// 语义注记：Temperature 单位 0.1 ℃；Power 单位 0.1 %（适配器功耗百分比，非瓦数）；FanRPM 为转/分。

import (
	"syscall"
	"unsafe"
)

var (
	modgdi32               = syscall.NewLazyDLL("gdi32.dll")
	moduser32              = syscall.NewLazyDLL("user32.dll")
	procD3DKMTQuery        = modgdi32.NewProc("D3DKMTQueryAdapterInfo")
	procD3DKMTOpenFromHDC  = modgdi32.NewProc("D3DKMTOpenAdapterFromHdc")
	procD3DKMTCloseAdapter = modgdi32.NewProc("D3DKMTCloseAdapter")
	procGetDC              = moduser32.NewProc("GetDC")
	procReleaseDC          = moduser32.NewProc("ReleaseDC")
	procEnumDisplayMon     = moduser32.NewProc("EnumDisplayMonitors")
	procGetDCNull          = moduser32.NewProc("GetDC")
)

const (
	kmtqaiTypeAdapterInfo = 0  // D3DKMTADAPTERINFO（LUID / 驱动类型 / 标志）
	kmtqaiTypePerfData    = 62 // KMTQAITYPE_ADAPTERPERFDATA（温度/功耗/风扇/显存频率）
)

// d3dkmtAdapterInfo 对应 D3DKMT_ADAPTERINFO（只取前部常用字段；后续字段按 C 布局留空）。
type d3dkmtAdapterInfo struct {
	AdapterHandle uintptr
	AdapterLuid   uint64 // LUID = 两个 ULONG
	NumSubsets    uint32
	NumSurfaces   uint32
	NumStencils   uint32
	DriverType    uint32
	DriverMajor   uint32
	DriverMinor   uint32
	Flags         uint32
	Segments      uint32
	_             uint32
	DedicatedMem  uint32 // 32 位截断风险（>4GB 不可信），仅作兜底
	SharedMem     uint32
}

// d3dkmtQueryAdapterInfoReq 对应 D3DKMT_QUERYADAPTERINFO。
type d3dkmtQueryAdapterInfoReq struct {
	hAdapter uintptr
	Type     uint32
	_        uint32
	pData    uintptr
	DataSize uint32
	_        uint32
}

// d3dkmtOpenAdapterFromHdc 对应 D3DKMT_OPENADAPTERFROMHDC。
type d3dkmtOpenAdapterFromHdc struct {
	hDC         uintptr // in
	hAdapter    uintptr // out
	AdapterLuid uint64  // out
	VidPnSource uint32  // out
}

// d3dkmtAdapterPerfData 对应 D3DKMT_ADAPTER_PERFDATA（D3DKMT_ALIGN64 强制 8 字节对齐）。
type d3dkmtAdapterPerfData struct {
	PhysicalAdapterIndex uint32 // in
	_                    uint32
	MemoryFrequency      uint64 // out：显存频率 Hz
	MaxMemoryFrequency   uint64 // out
	MaxMemoryFrequencyOC uint64 // out
	MemoryBandwidth      uint64 // out
	PCIEBandwidth        uint64 // out
	FanRPM               uint32 // out
	Power                uint32 // out：0.1% 单位
	Temperature          uint32 // out：0.1 ℃ 单位
	PowerStateOverride   uint8
}

// d3dkmtAdapter 一个已发现的图形适配器。
type d3dkmtAdapter struct {
	Idx    int
	Handle uintptr
	LUID   uint64
}

// enumerateD3DKMTAdapters 枚举显示器 DC 对应的适配器（去重按 LUID）。
func enumerateD3DKMTAdapters() []d3dkmtAdapter {
	var dcList []uintptr
	cb := syscall.NewCallback(func(hmon, hdc, lprect, lparam uintptr) uintptr {
		if hdc != 0 {
			dcList = append(dcList, hdc)
		}
		return 1 // 继续枚举
	})
	procEnumDisplayMon.Call(0, 0, cb, 0) // cb 已是 NewCallback 返回的函数指针
	if len(dcList) == 0 {
		// 枚举回调没给 DC 时退到桌面 DC（GetDC(NULL)）
		if hdc, _, _ := procGetDCNull.Call(0); hdc != 0 {
			dcList = append(dcList, hdc)
		}
	}

	seen := map[uint64]int{}
	var out []d3dkmtAdapter
	for _, hdc := range dcList {
		var p d3dkmtOpenAdapterFromHdc
		p.hDC = hdc
		r, _, _ := procD3DKMTOpenFromHDC.Call(uintptr(unsafe.Pointer(&p)))
		procReleaseDC.Call(0, hdc)
		if r != 0 || p.hAdapter == 0 {
			continue
		}
		if idx, ok := seen[p.AdapterLuid]; ok {
			_ = idx
			continue // 同一适配器的多显示器输出，只登记一次
		}
		seen[p.AdapterLuid] = len(out)
		out = append(out, d3dkmtAdapter{Idx: len(out), Handle: p.hAdapter, LUID: p.AdapterLuid})
	}
	return out
}

// d3dkmtQueryAdapterInfo 调 D3DKMTQueryAdapterInfo，返回 NTSTATUS。
func d3dkmtQueryAdapterInfo(hAdapter uintptr, typ uint32, pData unsafe.Pointer, size uint32) uint32 {
	var q d3dkmtQueryAdapterInfoReq
	q.hAdapter = hAdapter
	q.Type = typ
	q.pData = uintptr(pData)
	q.DataSize = size
	r, _, _ := procD3DKMTQuery.Call(uintptr(unsafe.Pointer(&q)))
	return uint32(r)
}

// d3dkmtPerfData 取适配器性能数据（温度/功耗/风扇/显存频率）；STATUS_SUCCESS=0。
func d3dkmtPerfData(hAdapter uintptr) (d3dkmtAdapterPerfData, bool) {
	var p d3dkmtAdapterPerfData
	p.PhysicalAdapterIndex = 0
	if st := d3dkmtQueryAdapterInfo(hAdapter, kmtqaiTypePerfData, unsafe.Pointer(&p), uint32(unsafe.Sizeof(p))); st != 0 {
		return p, false
	}
	return p, true
}

// d3dkmtAdapterInfoQuery 取 D3DKMT_ADAPTERINFO（LUID / 驱动类型 / 显存兜底）。
func d3dkmtAdapterInfoQuery(hAdapter uintptr) (d3dkmtAdapterInfo, bool) {
	var a d3dkmtAdapterInfo
	if st := d3dkmtQueryAdapterInfo(hAdapter, kmtqaiTypeAdapterInfo, unsafe.Pointer(&a), uint32(unsafe.Sizeof(a))); st != 0 {
		return a, false
	}
	return a, true
}
