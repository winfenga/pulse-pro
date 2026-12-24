//go:build windows

package provider

// PDH（性能计数器，pdh.dll）绑定：零外部依赖，直接 syscall（SRS E.2 / E.8）。
// 计数器路径一律用英文名（PdhAddEnglishCounterW），避开本机语言与实例名差异；
// 通配实例（`Processor(*)` 等）用 PdhGetFormattedCounterArrayW 一次取回全部实例。

import (
	"encoding/binary"
	"fmt"
	"math"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	modpdh           = syscall.NewLazyDLL("pdh.dll")
	procPdhOpenQuery = modpdh.NewProc("PdhOpenQueryW")
	procPdhCloseQ    = modpdh.NewProc("PdhCloseQuery")
	procPdhAddEng    = modpdh.NewProc("PdhAddEnglishCounterW")
	procPdhCollect   = modpdh.NewProc("PdhCollectQueryData")
	procPdhFmtValue  = modpdh.NewProc("PdhGetFormattedCounterValue") // 本机 pdh.dll 无 W 后缀导出
	procPdhFmtArray  = modpdh.NewProc("PdhGetFormattedCounterArrayW")
	procPdhPerfName  = modpdh.NewProc("PdhLookupPerfNameByIndexW")
)

const (
	pdhFmtDouble  = 0x00000200 // PDH_FMT_DOUBLE
	pdhFmtLarge   = 0x00000400 // PDH_FMT_LARGE（原始 LARGE_INTEGER）
	pdhFmtNOScale = 0x00000010 // PDH_FMT_NOSCALE：不做类型缩放
	pdhMoreData   = 0x800007D2 // PDH_MORE_DATA（与 PDH_CSTATUS_INVALID_DATA 同值）
)

// pdhFmtCounterValue 对应 PDH_FMT_COUNTERVALUE：CStatus + 联合体（long/ulonglong/double）。
// 联合体按 8 字节对齐，故显式留 4 字节填充。
type pdhFmtCounterValue struct {
	CStatus uint32
	_       uint32
	raw     [8]byte
}

func (v *pdhFmtCounterValue) double() float64 { return math.Float64frombits(le64(v.raw[:])) }
func (v *pdhFmtCounterValue) i64() int64      { return int64(le64(v.raw[:])) }

func le64(b []byte) uint64 { return binary.LittleEndian.Uint64(b) }

// pdhItemValue 通配数组里的一个实例读数。
type pdhItemValue struct {
	Name  string
	Value float64 // PDH_FMT_DOUBLE 时有效
	Raw   int64   // PDH_FMT_LARGE 时有效
}

func pdhOpenQuery() (uintptr, error) {
	var hq uintptr
	r, _, e := procPdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&hq)))
	if r != 0 {
		return 0, fmt.Errorf("PdhOpenQuery: %w", e)
	}
	return hq, nil
}

func pdhCloseQuery(hq uintptr) {
	if hq != 0 {
		procPdhCloseQ.Call(hq)
	}
}

// pdhAddCounter 添加一个计数器（英文名）。path 可含通配实例，如 `\Processor(*)\% Processor Time`。
func pdhAddCounter(hq uintptr, path string) (uintptr, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var hc uintptr
	r, _, e := procPdhAddEng.Call(hq, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&hc)))
	if r != 0 {
		return 0, fmt.Errorf("PdhAddEnglishCounter %q: %w", path, e)
	}
	return hc, nil
}

func pdhCollectQuery(hq uintptr) error {
	r, _, e := procPdhCollect.Call(hq)
	if r != 0 {
		return fmt.Errorf("PdhCollectQueryData: %w", e)
	}
	return nil
}

// pdhValueDouble 取格式化双精度值（% 类计数器）。
func pdhValueDouble(hc uintptr) (float64, bool) {
	var v pdhFmtCounterValue
	r, _, _ := procPdhFmtValue.Call(hc, pdhFmtDouble|pdhFmtNOScale, 0, uintptr(unsafe.Pointer(&v)))
	if r != 0 || v.CStatus != 0 {
		return 0, false
	}
	return v.double(), true
}

// pdhValueLarge 取原始 LARGE_INTEGER（字节/100ns 等原始量）。
func pdhValueLarge(hc uintptr) (int64, bool) {
	var v pdhFmtCounterValue
	r, _, _ := procPdhFmtValue.Call(hc, pdhFmtLarge|pdhFmtNOScale, 0, uintptr(unsafe.Pointer(&v)))
	if r != 0 || v.CStatus != 0 {
		return 0, false
	}
	return v.i64(), true
}

// utf16PtrString 把 NUL 结尾的 UTF-16 指针转 Go 字符串。
func utf16PtrString(p *uint16) string {
	if p == nil {
		return ""
	}
	s := unsafe.Slice(p, 512)
	for i, r := range s {
		if r == 0 {
			return string(utf16.Decode(s[:i]))
		}
	}
	return string(utf16.Decode(s))
}

// pdhCounterItems 取通配计数器的全部实例（先 sizing 调用，再实读；实例数变化时重试）。
func pdhCounterItems(hc uintptr, format uint32) ([]pdhItemValue, bool) {
	var size, count uint32
	r, _, _ := procPdhFmtArray.Call(hc, uintptr(format), uintptr(unsafe.Pointer(&size)), 0, 0)
	if r != pdhMoreData || size == 0 || count == 0 {
		return nil, false
	}
	var items []pdhFmtCounterItem
	for attempt := 0; attempt < 4; attempt++ {
		buf := make([]byte, size)
		items = make([]pdhFmtCounterItem, count)
		r, _, _ = procPdhFmtArray.Call(hc, uintptr(format), uintptr(unsafe.Pointer(&size)),
			uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&items[0])))
		if r != pdhMoreData {
			break
		}
	}
	out := make([]pdhItemValue, 0, count)
	for _, it := range items {
		if it.SzItemName == nil || it.Value.CStatus != 0 {
			continue
		}
		iv := pdhItemValue{Name: utf16PtrString(it.SzItemName)}
		if format&pdhFmtLarge != 0 {
			iv.Raw = it.Value.i64()
		} else {
			iv.Value = it.Value.double()
		}
		out = append(out, iv)
	}
	return out, len(out) > 0
}

// pdhFmtCounterItem 对应 PDH_FMT_COUNTERVALUE_ITEM_W。
type pdhFmtCounterItem struct {
	SzItemName *uint16
	Value      pdhFmtCounterValue
}

// pdhPerfNameByIndex 性能计数器索引 -> 本机语言名（诊断用；失败不补）。
func pdhPerfNameByIndex(idx uint32) (string, bool) {
	var buf [512]uint16
	var size uint32 = uint32(len(buf))
	r, _, _ := procPdhPerfName.Call(0, uintptr(idx), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r != 0 || size == 0 {
		return "", false
	}
	return utf16PtrString(&buf[0]), true
}
