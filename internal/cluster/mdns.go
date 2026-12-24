package cluster

// mdns.go：最小 mDNS（RFC 6762 子集，零依赖）——查询并收集同网段 pulsed 的通告。
//
// 只做 browse（查询 + 收答案），不做权威应答：同机多实例（:8420/:8421）各用临时端口，
// 避免争抢 5353；WSL2 的组播若不通则如实返回空列表（附录 D.3 语义，不假装发现）。
import (
	"context"
	"encoding/binary"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const mdnsAddr = "224.0.0.251:5353"
const serviceInstance = "_pulse._tcp.local"

// Peer mDNS 发现的对端。
type Peer struct {
	Instance string `json:"instance"` // 形如 pulse-<node>.<service>
	NodeID   string `json:"nodeId"`
	Platform string `json:"platform"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
}

type mdnsState struct {
	mu     sync.Mutex
	peers  map[string]Peer // instance -> peer
	seenAt map[string]int64
}

// MDNSBrowse 周期查询 _pulse._tcp.local 并收集答案；同时通告自己。
type MDNSBrowse struct {
	st       *mdnsState
	nodeID   string
	platform string
	port     int
}

func NewMDNSBrowse(nodeID, platform string, port int) *MDNSBrowse {
	return &MDNSBrowse{st: &mdnsState{peers: map[string]Peer{}, seenAt: map[string]int64{}},
		nodeID: nodeID, platform: platform, port: port}
}

func (m *MDNSBrowse) instanceName() string { return "pulse-" + m.nodeID + "." + serviceInstance }

// announceOnce 组播一份自己的 PTR/SRV/TXT 通告（RFC 6762 gratuitous announce 的简化版）。
func (m *MDNSBrowse) announceOnce() {
	addr, err := net.ResolveUDPAddr("udp4", mdnsAddr)
	if err != nil {
		return
	}
	c, err := net.DialUDP("udp4", nil, addr)
	if err != nil {
		return
	}
	defer c.Close()
	c.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
	c.Write(encodeAnnounce(m.instanceName(), m.nodeID, m.platform, m.port))
}

func (m *MDNSBrowse) Peers() []Peer {
	m.st.mu.Lock()
	defer m.st.mu.Unlock()
	out := []Peer{}
	for _, p := range m.st.peers {
		out = append(out, p)
	}
	return out
}

// Run 监听 5353（SO_REUSEADDR + 加组）：收同网段通告/查询，并周期 gratuitous 通告。
// 同机多实例靠 REUSEADDR 共存；组播环回（IP_MULTICAST_LOOP 默认开）使同宿主实例互见。
func (m *MDNSBrowse) Run(ctx <-chan struct{}, repeat time.Duration) {
	// REUSEADDR 必须在 bind 之前设置（Linux 的 bind 重叠检查发生在 bind 时刻），
	// 否则同机第二个实例 5353 被占 → 退化为临时端口查询模式 → 收不到组播通告。
	lc := net.ListenConfig{Control: func(network, address string, c syscall.RawConn) error {
		var serr error
		c.Control(func(fd uintptr) {
			serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
		})
		return serr
	}}
	pc, err := lc.ListenPacket(context.Background(), "udp4", "0.0.0.0:5353")
	if err != nil {
		// 极端情况（无 REUSEADDR 权限等）：退化为临时端口查询模式
		for {
			m.announceOnce()
			m.queryOnce(1500 * time.Millisecond)
			select {
			case <-ctx:
				return
			case <-time.After(repeat):
			}
		}
	}
	defer pc.Close()
	uc, ok := pc.(*net.UDPConn)
	if ok {
		sc, serr := uc.SyscallConn()
		if serr == nil {
			sc.Control(func(fd uintptr) {
				syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
				syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_LOOP, 1)
			})
		}
		// 加组：每个非回环 IPv4 接口发一次 IP_ADD_MEMBERSHIP
		ifs, _ := net.Interfaces()
		for _, ifi := range ifs {
			if ifi.Flags&net.FlagUp == 0 {
				continue
			}
			addrs, _ := ifi.Addrs()
			for _, a := range addrs {
				ipn, ok := a.(*net.IPNet)
				if !ok || ipn.IP.To4() == nil {
					continue
				}
				var mreq ipMR
				copy(mreq.multi[:], net.ParseIP("224.0.0.251").To4()) // imr_multiaddr 必须是组播地址
				copy(mreq.iface[:], ipn.IP.To4())
				if sc != nil {
					sc.Control(func(fd uintptr) {
						syscall.Syscall6(syscall.SYS_SETSOCKOPT, fd, syscall.IPPROTO_IP,
							syscall.IP_ADD_MEMBERSHIP, uintptr(unsafe.Pointer(&mreq)),
							uintptr(unsafe.Sizeof(mreq)), 0)
					})
				}
			}
		}
	}
	group, _ := net.ResolveUDPAddr("udp4", mdnsAddr)
	pkt := encodeAnnounce(m.instanceName(), m.nodeID, m.platform, m.port)
	buf := make([]byte, 4096)
	tick := time.NewTicker(repeat)
	defer tick.Stop()
	for {
		// 通告 + 查询各发一份
		pc.WriteTo(pkt, group)
		pc.WriteTo(encodeQuery(serviceInstance), group)
		deadline := time.Now().Add(2 * time.Second)
		if uc != nil {
			uc.SetReadDeadline(deadline)
		}
		select {
		case <-ctx:
			return
		default:
		}
		for {
			if uc != nil {
				uc.SetReadDeadline(deadline)
			}
			n, src, err := pc.ReadFrom(buf)
			if err != nil {
				break
			}
			if os.Getenv("PULSE_MDNS_DEBUG") != "" {
				log.Printf("mdns recv %d bytes from %s an=%d", n, src, n2uint16(buf, 6))
			}
			m.absorb(buf[:n], src)
		}
		select {
		case <-ctx:
			return
		case <-tick.C:
		}
	}
}

func (m *MDNSBrowse) queryOnce(wait time.Duration) {
	addr, err := net.ResolveUDPAddr("udp4", mdnsAddr)
	if err != nil {
		return
	}
	c, err := net.DialUDP("udp4", nil, addr)
	if err != nil {
		return
	}
	defer c.Close()
	c.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
	c.Write(encodeQuery(serviceInstance))
	c.SetReadDeadline(time.Now().Add(wait))
	buf := make([]byte, 4096)
	for {
		n, src, err := c.ReadFromUDP(buf)
		if err != nil {
			return
		}
		m.absorb(buf[:n], src)
	}
}

func (m *MDNSBrowse) absorb(pkt []byte, src net.Addr) {
	if len(pkt) < 12 {
		return
	}
	host := ""
	if s := src.String(); s != "" {
		h, _, err := net.SplitHostPort(s)
		if err == nil {
			host = h
		} else {
			host = s
		}
	}
	anCount := int(binary.BigEndian.Uint16(pkt[6:8]))
	nsCount := int(binary.BigEndian.Uint16(pkt[8:10]))
	off := 12
	for i := 0; i < int(binary.BigEndian.Uint16(pkt[4:6])); i++ { // questions
		off, _ = skipName(pkt, off)
		off += 4
	}
	total := anCount + nsCount
	instances := map[string]string{} // instance -> name label
	srv := map[string]struct {
		port   int
		target string
	}{}
	txt := map[string]string{}
	for i := 0; i < total; i++ {
		off, _ = skipName(pkt, off)
		if off+10 > len(pkt) {
			return
		}
		rtype := binary.BigEndian.Uint16(pkt[off : off+2])
		rdLen := int(binary.BigEndian.Uint16(pkt[off+8 : off+10]))
		if os.Getenv("PULSE_MDNS_DEBUG") != "" {
			log.Printf("mdns rec#%d off=%d rtype=%d rdLen=%d pktlen=%d", i, off, rtype, rdLen, len(pkt))
		}
		if off+10+rdLen > len(pkt) {
			return
		}
		rd := pkt[off+10 : off+10+rdLen]
		off += 10 + rdLen
		switch rtype {
		case 12: // PTR：rdata = 实例名
			if s, ok := decodeName(pkt, off-rdLen-10+2+8); ok {
				_ = s
			}
			// PTR 的 rdata 是名字，直接从 rd 解
			if s, ok := decodeNameFrom(pkt, off-rdLen-10, rd); ok {
				instances[s] = s
			}
		case 33: // SRV：priority(2) weight(2) port(2) target(name)
			if len(rd) >= 6 {
				port := int(binary.BigEndian.Uint16(rd[4:6]))
				if t, ok := decodeNameFrom(pkt, off-rdLen, rd[6:]); ok {
					srv[t] = struct {
						port   int
						target string
					}{port, t}
					_ = port
				}
			}
		case 16: // TXT：键值串
			txt[srvTargetOf(instances, srv)] = strings.Join(txtStrings(rd), ",")
		}
	}
	// 汇总：instance -> (node, platform, host, port)
	m.st.mu.Lock()
	defer m.st.mu.Unlock()
	for inst := range instances {
		p := Peer{Instance: inst, Host: host}
		for t, s := range srv {
			_ = t
			p.Port = s.port
			break
		}
		for t, s := range txt {
			_ = t
			for _, kv := range strings.Split(s, ",") {
				if k, v, ok := strings.Cut(kv, "="); ok {
					switch k {
					case "node":
						p.NodeID = v
					case "platform":
						p.Platform = v
					}
				}
			}
			break
		}
		if p.NodeID == "" {
			p.NodeID = strings.TrimSuffix(strings.TrimPrefix(inst, "pulse-"), "."+serviceInstance)
		}
		if p.NodeID == m.nodeID {
			continue // 自己的通告不算发现
		}
		m.st.peers[inst] = p
		m.st.seenAt[inst] = time.Now().UnixMilli()
		if os.Getenv("PULSE_MDNS_DEBUG") != "" {
			log.Printf("mdns discover %s node=%s host=%s port=%d", inst, p.NodeID, p.Host, p.Port)
		}
	}
}

func srvTargetOf(instances map[string]string, srv map[string]struct {
	port   int
	target string
}) string {
	for t := range srv {
		return t
	}
	return ""
}

func txtStrings(rd []byte) []string {
	out := []string{}
	for len(rd) > 0 {
		l := int(rd[0])
		rd = rd[1:]
		if l == 0 || l > len(rd) {
			break
		}
		out = append(out, string(rd[:l]))
		rd = rd[l:]
	}
	return out
}

func encodeQuery(name string) []byte {
	var b []byte
	b = append(b, 0, 0, 0x00, 0x00, 0, 0, 0, 0, 0, 0) // id, flags, counts
	b = append(b, 0, 1, 0, 0, 0, 0)                   // qdcount=1
	for _, lab := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		b = append(b, byte(len(lab)))
		b = append(b, lab...)
	}
	b = append(b, 0)
	b = append(b, 0, 12, 0, 1) // PTR
	return b
}

func skipName(pkt []byte, off int) (int, bool) {
	for {
		if off >= len(pkt) {
			return off, false
		}
		l := int(pkt[off])
		if l == 0 {
			return off + 1, true
		}
		if l&0xC0 == 0xC0 { // 压缩指针
			return off + 2, true
		}
		off += 1 + l
	}
}

// decodeNameFrom 在 pkt 上下文中解码一个名字（支持压缩指针）。
func decodeNameFrom(pkt []byte, base int, rd []byte) (string, bool) {
	// rd 是名字字节流；压缩指针指向 pkt 内偏移（以 pkt 起点为基准）
	var parts []string
	off := 0
	hops := 0
	for {
		if off >= len(rd) {
			break
		}
		l := int(rd[off])
		if l&0xC0 == 0xC0 {
			ptr := int(binary.BigEndian.Uint16(rd[off:off+2]) & 0x3FFF)
			if ptr >= len(pkt) {
				break
			}
			sub, _ := decodeNameFrom(pkt, 0, pkt[ptr:])
			parts = append(parts, sub)
			break
		}
		if l == 0 {
			off++
			break
		}
		off++
		if off+l > len(rd) {
			break
		}
		parts = append(parts, string(rd[off:off+l]))
		off += l
		hops++
		if hops > 20 {
			break
		}
	}
	return strings.Join(parts, "."), len(parts) > 0
}

func decodeName(pkt []byte, off int) (string, bool) { return "", false }

// encodeAnnounce 构造一份响应通告包：PTR(服务) + SRV(端口/目标) + TXT(node/platform)。
func encodeAnnounce(instance, nodeID, platform string, port int) []byte {
	var b []byte
	b = append(b, 0, 0, 0x84, 0x00, 0, 0, 0, 3, 0, 0, 0, 0) // 响应、权威、qd=0 an=3 ns=0 ar=0（12 字节头）
	rec := func(name string, rtype uint16, ttl uint32, rd []byte) {
		b = append(b, encodeName(name)...)
		b = append(b, byte(rtype>>8), byte(rtype))
		b = append(b, 0x80, 0x01) // cache-flush
		b = append(b, byte(ttl>>24), byte(ttl>>16), byte(ttl>>8), byte(ttl))
		b = append(b, byte(len(rd)>>8), byte(len(rd)))
		b = append(b, rd...)
	}
	// PTR：_pulse._tcp.local -> 实例名
	rec(serviceInstance, 12, 120, encodeName(instance))
	// SRV：实例名 -> 端口 + 目标（目标用 <node>.local，接收方以源地址为准）
	var srv []byte
	srv = append(srv, 0, 0, 0, 0, byte(port>>8), byte(port))
	srv = append(srv, encodeName(nodeID+".local")...)
	rec(instance, 33, 120, srv)
	// TXT：node / platform
	var txt []byte
	for _, kv := range []string{"node=" + nodeID, "platform=" + platform} {
		txt = append(txt, byte(len(kv)))
		txt = append(txt, kv...)
	}
	txt = append(txt, 0)
	rec(instance, 16, 120, txt)
	return b
}

func n2uint16(b []byte, off int) int {
	if off+2 > len(b) {
		return 0
	}
	return int(binary.BigEndian.Uint16(b[off : off+2]))
}

func encodeName(name string) []byte {
	var b []byte
	for _, lab := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		b = append(b, byte(len(lab)))
		b = append(b, lab...)
	}
	b = append(b, 0)
	return b
}

// ipMR = struct ip_mreq（IP_ADD_MEMBERSHIP 载荷）。
type ipMR struct {
	multi [4]byte
	iface [4]byte
}
