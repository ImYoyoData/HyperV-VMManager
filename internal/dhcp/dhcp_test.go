package dhcp

import (
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"
)

func TestUsableRange(t *testing.T) {
	_, network, err := net.ParseCIDR("192.168.100.0/24")
	if err != nil {
		t.Fatal(err)
	}
	start, end := usableRange(*network, net.ParseIP("192.168.100.1").To4())
	if start.String() != "192.168.100.2" {
		t.Fatalf("起始地址 = %s, want 192.168.100.2", start)
	}
	if end.String() != "192.168.100.254" {
		t.Fatalf("结束地址 = %s, want 192.168.100.254", end)
	}
}

func TestParseDiscoverAndBuildOffer(t *testing.T) {
	mac, _ := net.ParseMAC("00:15:5d:01:02:03")
	req, err := parsePacket(testDiscover(mac))
	if err != nil {
		t.Fatal(err)
	}
	if req.messageType() != messageDiscover {
		t.Fatalf("消息类型 = %d, want %d", req.messageType(), messageDiscover)
	}
	if req.chaddr.String() != mac.String() {
		t.Fatalf("MAC = %s, want %s", req.chaddr, mac)
	}

	_, network, _ := net.ParseCIDR("192.168.100.0/24")
	reply := buildReply(req, replyOptions{
		messageType:  messageOffer,
		yourIP:       net.ParseIP("192.168.100.20").To4(),
		serverIP:     net.ParseIP("192.168.100.1").To4(),
		mask:         network.Mask,
		router:       net.ParseIP("192.168.100.1").To4(),
		dns:          []net.IP{net.ParseIP("223.5.5.5").To4()},
		broadcast:    broadcastOf(*network),
		leaseSeconds: 7200,
	})
	if len(reply) < 300 {
		t.Fatalf("响应长度 = %d, want >= 300", len(reply))
	}
	if reply[0] != bootReply {
		t.Fatalf("op = %d, want %d", reply[0], bootReply)
	}
	if got := net.IP(reply[16:20]).String(); got != "192.168.100.20" {
		t.Fatalf("yiaddr = %s, want 192.168.100.20", got)
	}
	if binary.BigEndian.Uint32(reply[236:240]) != magicCookie {
		t.Fatal("响应缺少 DHCP magic cookie")
	}
	// 选项区第一个选项应该是消息类型 OFFER。
	if reply[240] != optionMessageType || reply[242] != messageOffer {
		t.Fatalf("首个选项 = %v, want message type OFFER", reply[240:243])
	}
}

func TestAllocateStickyAndUnique(t *testing.T) {
	_, network, _ := net.ParseCIDR("192.168.100.0/24")
	start, end := usableRange(*network, net.ParseIP("192.168.100.1").To4())
	srv := &server{
		serverIP:   net.ParseIP("192.168.100.1").To4(),
		networkIP:  *network,
		rangeStart: start,
		rangeEnd:   end,
		leases:     map[string]*leaseEntry{},
		byIP:       map[string]string{},
		declined:   map[string]time.Time{},
	}
	macA := "aa:bb:cc:00:00:01"
	macB := "aa:bb:cc:00:00:02"
	first := srv.allocate(macA, nil, "vm-a")
	if first == nil {
		t.Fatal("没有分配到地址")
	}
	if !srv.inPool(first) {
		t.Fatalf("分配地址 %s 不在地址池内", first)
	}
	again := srv.allocate(macA, nil, "vm-a")
	if !again.Equal(first) {
		t.Fatalf("同一 MAC 再次分配 = %s, want %s", again, first)
	}
	second := srv.allocate(macB, nil, "vm-b")
	if second == nil {
		t.Fatal("第二个 MAC 没有分配到地址")
	}
	if second.Equal(first) {
		t.Fatalf("两个 MAC 分到了同一个地址 %s", first)
	}
	if !srv.confirm(macB, second, "vm-b") {
		t.Fatal("确认租约失败")
	}
	leases := srv.leaseSnapshot()
	if len(leases) != 2 {
		t.Fatalf("租约数量 = %d, want 2", len(leases))
	}
}

func testDiscover(mac net.HardwareAddr) []byte {
	data := make([]byte, 240)
	data[0] = bootRequest
	data[1] = 1
	data[2] = byte(len(mac))
	copy(data[4:8], []byte{0x12, 0x34, 0x56, 0x78})
	copy(data[28:44], mac)
	binary.BigEndian.PutUint32(data[236:240], magicCookie)
	data = append(data, optionMessageType, 1, messageDiscover, optionEnd)
	return data
}

func TestNormalizeNATPrefix(t *testing.T) {
	network, err := cidrFromPrefix(" 192.168.100.0/24 ")
	if err != nil {
		t.Fatal(err)
	}
	if network.String() != "192.168.100.0/24" {
		t.Fatalf("网段 = %s", network.String())
	}
	if !strings.HasPrefix(network.IP.String(), "192.168.100.") {
		t.Fatalf("网段地址异常: %s", network.IP)
	}
}
