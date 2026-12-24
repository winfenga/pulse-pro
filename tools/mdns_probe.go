//go:build ignore

package main

import (
	"fmt"
	"net"
	"syscall"
	"time"
	"unsafe"
)

type ipMR struct{ multi, iface [4]byte }

func main() {
	lc := net.ListenConfig{Control: func(n, a string, c syscall.RawConn) error {
		var err error
		c.Control(func(fd uintptr) { err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1) })
		return err
	}}
	pc, err := lc.ListenPacket(nil, "udp4", "0.0.0.0:5353")
	fmt.Println("listen:", err)
	uc := pc.(*net.UDPConn)
	sc, _ := uc.SyscallConn()
	sc.Control(func(fd uintptr) {
		fmt.Println("loop:", syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_LOOP, 1))
	})
	ifs, _ := net.Interfaces()
	for _, ifi := range ifs {
		addrs, _ := ifi.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			var mreq ipMR
			copy(mreq.multi[:], ipn.IP.To4())
			copy(mreq.iface[:], ipn.IP.To4())
			sc.Control(func(fd uintptr) {
				r, _, e := syscall.Syscall6(syscall.SYS_SETSOCKOPT, fd, syscall.IPPROTO_IP,
					syscall.IP_ADD_MEMBERSHIP, uintptr(unsafe.Pointer(&mreq)), uintptr(unsafe.Sizeof(mreq)), 0)
				fmt.Printf("join %s %s -> %d %v\n", ifi.Name, ipn.IP, r, e)
			})
		}
	}
	g, _ := net.ResolveUDPAddr("udp4", "224.0.0.251:5353")
	pc.WriteTo([]byte("hello-mdns"), g)
	uc.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 512)
	n, src, err := pc.ReadFrom(buf)
	fmt.Println("read:", n, src, err)
}
