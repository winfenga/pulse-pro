//go:build windows

// winprobe：M7 调试探针（PDH 通配数组 / D3DKMT 适配器 / 进程计数器命名）。
// 用法：GOOS=windows go build -o winprobe.exe tools/winprobe.go && winprobe.exe
package main

import (
	"fmt"
	"math"
	"syscall"
	"unsafe"
)

var (
	modpdh    = syscall.NewLazyDLL("pdh.dll")
	pOpen     = modpdh.NewProc("PdhOpenQueryW")
	pAdd      = modpdh.NewProc("PdhAddEnglishCounterW")
	pAddW     = modpdh.NewProc("PdhAddCounterW")
	pCollect  = modpdh.NewProc("PdhCollectQueryData")
	pArr      = modpdh.NewProc("PdhGetFormattedCounterArrayW")
	pVal      = modpdh.NewProc("PdhGetFormattedCounterValue")
	modgdi    = syscall.NewLazyDLL("gdi32.dll")
	moduser   = syscall.NewLazyDLL("user32.dll")
	pEnumMon  = moduser.NewProc("EnumDisplayMonitors")
	pGetDC    = moduser.NewProc("GetDC")
	pOpenAdp  = modgdi.NewProc("D3DKMTOpenAdapterFromHdc")
	pRelDC    = moduser.NewProc("ReleaseDC")
	pQueryAdp = modgdi.NewProc("D3DKMTQueryAdapterInfo")
)

type fmtCounterValue struct {
	CStatus uint32
	_       uint32
	raw     [8]byte
}

type fmtCounterItem struct {
	Name  *uint16
	Value fmtCounterValue
}

func u16s(p *uint16) string {
	if p == nil {
		return ""
	}
	s := unsafe.Slice(p, 256)
	for i, r := range s {
		if r == 0 {
			return string(rune(0))[:0] + wtf(s[:i])
		}
	}
	return wtf(s)
}

func wtf(s []uint16) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		out = append(out, rune(r))
	}
	return string(out)
}

func add(hq uintptr, path string) uintptr {
	p, _ := syscall.UTF16PtrFromString(path)
	var hc uintptr
	r, _, _ := pAdd.Call(hq, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&hc)))
	fmt.Printf("add %-55s -> h=%d r=%d\n", path, hc, r)
	return hc
}

func arr(hc uintptr, format uint32) {
	var size, count uint32
	r, _, _ := pArr.Call(hc, uintptr(format), uintptr(unsafe.Pointer(&size)), 0, 0)
	fmt.Printf("  array size-call r=%#x size=%d count=%d\n", r, size, count)
	if r != 0x800007D2 || size == 0 {
		return
	}
	buf := make([]byte, size)
	items := make([]fmtCounterItem, count)
	r, _, _ = pArr.Call(hc, uintptr(format), uintptr(unsafe.Pointer(&size)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&items[0])))
	fmt.Printf("  array read r=%#x size=%d count=%d\n", r, size, count)
	for i, it := range items {
		if i > 6 {
			fmt.Println("  ...")
			break
		}
		fmt.Printf("   item %q status=%#x raw=%d dbl=%g\n", u16s(it.Name), it.Value.CStatus,
			int64(uint64(it.Value.raw[0])|uint64(it.Value.raw[1])<<8|uint64(it.Value.raw[2])<<16|uint64(it.Value.raw[3])<<24|
				uint64(it.Value.raw[4])<<32|uint64(it.Value.raw[5])<<40|uint64(it.Value.raw[6])<<48|uint64(it.Value.raw[7])<<56),
			fmtDouble(it.Value))
	}
}

func fmtDouble(v fmtCounterValue) float64 {
	u := uint64(0)
	for i := 7; i >= 0; i-- {
		u = u<<8 | uint64(v.raw[i])
	}
	return math.Float64frombits(u)
}

func val(hc uintptr, format uint32) {
	var v fmtCounterValue
	r, _, _ := pVal.Call(hc, uintptr(format), 0, uintptr(unsafe.Pointer(&v)))
	fmt.Printf("  value r=%#x status=%#x raw=%d dbl=%g\n", r, v.CStatus,
		int64(uint64(v.raw[0])|uint64(v.raw[1])<<8|uint64(v.raw[2])<<16|uint64(v.raw[3])<<24|
			uint64(v.raw[4])<<32|uint64(v.raw[5])<<40|uint64(v.raw[6])<<48|uint64(v.raw[7])<<56), fmtDouble(v))
}

type openFromHdc struct {
	hDC      uintptr
	hAdapter uintptr
	luid     uint64
	vidpn    uint32
}

type queryAdpInfo struct {
	hAdapter uintptr
	typ      uint32
	_        uint32
	pData    uintptr
	size     uint32
	_        uint32
}

type perfData struct {
	physIdx uint32
	_       uint32
	memFreq uint64
	maxFreq uint64
	maxOC   uint64
	memBw   uint64
	pcieBw  uint64
	fanRPM  uint32
	power   uint32
	temp    uint32
	pso     uint8
}

func main() {
	var hq uintptr
	pOpen.Call(0, 0, uintptr(unsafe.Pointer(&hq)))
	fmt.Println("query hq =", hq)
	paths := []string{
		`\Processor(*)\% Processor Time`,
		`\Process(*)\ID Process`,
		`\Process(*)\Working Set`,
		`\Process(*)\% Processor Time`,
		`\Process(*)\IO Data Read Bytes/sec`,
		`\Process(*)\IO Data Bytes/sec`,
		`\Process(*)\IO Data Read Bytes/sec`,
		`\Process V2(*)\% Processor Time`,
		`\PhysicalDisk(*)\Disk Read Bytes/sec`,
		`\Network Interface(*)\Bytes Received/sec`,
		`\GPU Engine(*)\Utilization Percentage`,
		`\GPU Adapter Memory(*)\Dedicated Usage`,
		`\GPU Process Memory(*)\Dedicated Usage`,
	}
	handles := map[string]uintptr{}
	for _, p := range paths {
		handles[p] = add(hq, p)
	}
	for i := 0; i < 3; i++ {
		pCollect.Call(hq)
	}
	fmt.Println("--- arrays ---")
	arr(handles[`\Processor(*)\% Processor Time`], 0x210)
	arr(handles[`\Process(*)\ID Process`], 0x410)
	arr(handles[`\Process(*)\Working Set`], 0x410)
	arr(handles[`\GPU Engine(*)\Utilization Percentage`], 0x210)
	arr(handles[`\GPU Adapter Memory(*)\Dedicated Usage`], 0x410)
	arr(handles[`\GPU Process Memory(*)\Dedicated Usage`], 0x410)
	// 预分配缓冲直接读（绕过 sizing 调用）
	arrBuf(handles[`\Processor(*)\% Processor Time`], 0x210)
	arrBuf(handles[`\Process(*)\ID Process`], 0x410)
	arrBuf(handles[`\GPU Engine(*)\Utilization Percentage`], 0x210)
	val(handles[`\Processor(*)\% Processor Time`], 0x210)
	val(handles[`\GPU Engine(*)\Utilization Percentage`], 0x210)
	fmt.Println("--- values ---")
	val(add(hq, `\Processor(_Total)\% Processor Time`), 0x210)
	val(add(hq, `\Process(_Total)\% Processor Time`), 0x210)

	fmt.Println("--- d3dkmt ---")
	var dcList []uintptr
	cb := syscall.NewCallback(func(hmon, hdc, rect, data uintptr) uintptr {
		dcList = append(dcList, hdc)
		return 1
	})
	r, _, _ := pEnumMon.Call(0, 0, cb, 0)
	fmt.Println("enummon r =", r, "dcs =", len(dcList))
	fmt.Println("--- d3dkmt (monitor DCs) ---")
	for _, hdc := range dcList {
		var o openFromHdc
		o.hDC = hdc
		r2, _, _ := pOpenAdp.Call(uintptr(unsafe.Pointer(&o)))
		fmt.Printf("  hdc=%#x open r=%#x hAdapter=%#x luid=%#x\n", hdc, r2, o.hAdapter, o.luid)
		pRelDC.Call(0, hdc)
		if o.hAdapter == 0 {
			continue
		}
		var pd perfData
		var q queryAdpInfo
		q.hAdapter = o.hAdapter
		q.typ = 62
		q.pData = uintptr(unsafe.Pointer(&pd))
		q.size = uint32(unsafe.Sizeof(pd))
		r3, _, _ := pQueryAdp.Call(uintptr(unsafe.Pointer(&q)))
		fmt.Printf("  perf r=%#x memFreq=%d fan=%d power=%d temp=%d\n", r3, pd.memFreq, pd.fanRPM, pd.power, pd.temp)
	}
	// GetDC(NULL) 路径
	hdc0, _, _ := pGetDC.Call(0)
	var o2 openFromHdc
	o2.hDC = hdc0
	r4, _, _ := pOpenAdp.Call(uintptr(unsafe.Pointer(&o2)))
	fmt.Printf("  screenDC=%#x open r=%#x hAdapter=%#x luid=%#x\n", hdc0, r4, o2.hAdapter, o2.luid)
	if o2.hAdapter != 0 {
		var pd2 perfData
		var q2 queryAdpInfo
		q2.hAdapter = o2.hAdapter
		q2.typ = 62
		q2.pData = uintptr(unsafe.Pointer(&pd2))
		q2.size = uint32(unsafe.Sizeof(pd2))
		r5, _, _ := pQueryAdp.Call(uintptr(unsafe.Pointer(&q2)))
		fmt.Printf("  perf(screen) r=%#x memFreq=%d fan=%d power=%d temp=%d\n", r5, pd2.memFreq, pd2.fanRPM, pd2.power, pd2.temp)
		for _, t := range []uint32{0, 1, 2, 3, 4, 5, 6, 7, 8, 60, 61, 62, 63, 64} {
			var pd3 perfData
			var q3 queryAdpInfo
			q3.hAdapter = o2.hAdapter
			q3.typ = t
			q3.pData = uintptr(unsafe.Pointer(&pd3))
			q3.size = uint32(unsafe.Sizeof(pd3))
			r6, _, _ := pQueryAdp.Call(uintptr(unsafe.Pointer(&q3)))
			fmt.Printf("  type=%d r=%#x memFreq=%d fan=%d power=%d temp=%d\n", t, r6, pd3.memFreq, pd3.fanRPM, pd3.power, pd3.temp)
		}
	}
}

func addW(hq uintptr, path string) uintptr {
	p, _ := syscall.UTF16PtrFromString(path)
	var hc uintptr
	r, _, _ := pAddW.Call(hq, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&hc)))
	fmt.Printf("addW %-50s -> h=%d r=%#x\n", path, hc, r)
	return hc
}

func probeW() {
	var hq uintptr
	pOpen.Call(0, 0, uintptr(unsafe.Pointer(&hq)))
	h1 := addW(hq, `\Processor(*)\% Processor Time`)
	h2 := addW(hq, `\GPU Engine(*)\Utilization Percentage`)
	h3 := addW(hq, `\Process(*)\Working Set`)
	for i := 0; i < 2; i++ {
		pCollect.Call(hq)
	}
	arrBuf(h1, 0x210)
	arrBuf(h2, 0x210)
	arrBuf(h3, 0x410)
}

func init() { probeW() }

func arrBuf(hc uintptr, format uint32) {
	size := uint32(1 << 20)
	count := uint32(4096)
	buf := make([]byte, size)
	items := make([]fmtCounterItem, count)
	r, _, _ := pArr.Call(hc, uintptr(format), uintptr(unsafe.Pointer(&size)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&items[0])))
	fmt.Printf("  arrBuf r=%#x size=%d count=%d\n", r, size, count)
	for i, it := range items {
		if i > 8 {
			fmt.Println("  ...")
			break
		}
		fmt.Printf("   item %q status=%#x\n", u16s(it.Name), it.Value.CStatus)
	}
}
