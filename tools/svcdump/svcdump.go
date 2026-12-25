//go:build windows

// svcdump：直接问 SCM 要服务记录（M8 排障）：OpenService + QueryServiceStatusEx。
// 用法：svcdump.exe [服务名]（默认 SvcMin）。RUNNING 时跑。
package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

type statusEx struct {
	dwServiceType             uint32
	dwCurrentState            uint32
	dwControlsAccepted        uint32
	dwWin32ExitCode           uint32
	dwServiceSpecificExitCode uint32
	dwCheckPoint              uint32
	dwWaitHint                uint32
}

func main() {
	svcName := "SvcMin"
	if len(os.Args) > 1 {
		svcName = os.Args[1]
	}
	adv := syscall.NewLazyDLL("advapi32.dll")
	osm, open, qss := adv.NewProc("OpenSCManagerW"), adv.NewProc("OpenServiceW"), adv.NewProc("QueryServiceStatusEx")
	scm, _, e0 := osm.Call(0, 0, 1) // SC_MANAGER_CONNECT
	fmt.Println("scm h=", scm, "err=", e0)
	name, _ := syscall.UTF16PtrFromString(svcName)
	h, _, e := open.Call(0, uintptr(unsafe.Pointer(name)), 0xF001F) // CONNECT|QUERY_CONFIG|QUERY_STATUS
	h, _, e = open.Call(scm, uintptr(unsafe.Pointer(name)), 0xF001F)
	fmt.Println("open h=", h, "err=", e)
	buf := make([]byte, 1024)
	st := (*statusEx)(unsafe.Pointer(&buf[0]))
	st.dwServiceType = 0x10 // SC_STATUS_PROCESS 的 buffer type 约定
	var got uint32
	r, _, e2 := qss.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&got)))
	fmt.Printf("qss r=%d err=%v\n", r != 0, e2)
	fmt.Printf("state=%d accepted=%d cp=%d hint=%d winexit=%d spexit=%d\n",
		st.dwCurrentState, st.dwControlsAccepted, st.dwCheckPoint, st.dwWaitHint,
		st.dwWin32ExitCode, st.dwServiceSpecificExitCode)
	// 枚举全部服务记录，数同名的有几条（隐藏 delete-pending 记录假设）。
	enum := adv.NewProc("EnumServicesStatusExW")
	buf2 := make([]byte, 64*1024)
	var need, returned, resume uint32
	for {
		r, _, e := enum.Call(scm, 0, /*SC_ENUM_PROCESS_INFO*/
			0x30, /*SERVICE_WIN32_SHARE|OWN*/
			0, 0,
			uintptr(unsafe.Pointer(&buf2[0])), uintptr(len(buf2)),
			uintptr(unsafe.Pointer(&need)), uintptr(unsafe.Pointer(&returned)),
			uintptr(unsafe.Pointer(&resume)))
		if r == 0 {
			fmt.Println("enum err:", e, "need=", need)
			break
		}
		fmt.Println("enum page: returned=", returned, "need=", need, "resume=", resume)
		// SERVICE_STATUS_PROCESS: 7×DWORD + pid(4) = 32B; 名字偏移在结构后（变长）。
		// 简化：逐条扫 buf2 找 svcName（UTF16），打印其后随附状态太复杂——只数名字出现次数。
		n := 0
		b := buf2
		for i := 0; i+1 < len(b); i += 2 {
			if *(*uint16)(unsafe.Pointer(&b[i])) == uint16('S') {
				// 粗匹配：检查是否 svcName 前缀
				ok := true
				for j, c := range []rune(svcName) {
					if i+(j+1)*2 >= len(b) || *(*uint16)(unsafe.Pointer(&b[i+(j+1)*2])) != uint16(c) {
						ok = false
						break
					}
				}
				if ok {
					n++
					fmt.Printf("enum hit #%d at offset %d\n", n, i)
				}
			}
		}
		if resume == 0 {
			break
		}
	}
	fmt.Println("enum done")
}
