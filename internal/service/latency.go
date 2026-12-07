package service

import (
	"fmt"
	"net"
	"strings"
	"time"

	"hypervvmmanager/internal/hyperv"
)

type latencyEntry struct {
	address string
	expires time.Time
}

// latencyAddressTTL 是虚拟机 IP 解析结果的缓存时间。虚拟机 IP 变化通常
// 发生在重启或切换网络之后，30 秒足够及时，也能避免每 3 秒跑 PowerShell。
const latencyAddressTTL = 30 * time.Second

// MeasureVMLatency 对虚拟机 3389 端口做一次短 TCP 连接，返回连接耗时。
// 前端把它和浏览器到管理服务的往返时间相加，作为远程桌面延迟指示。
func (s *HyperVService) MeasureVMLatency(vmName, networkName string) (*hyperv.VMLatency, error) {
	vmName = strings.TrimSpace(vmName)
	if vmName == "" {
		return nil, fmt.Errorf("虚拟机名称不能为空")
	}
	key := vmName + "|" + networkName

	s.latencyMu.Lock()
	entry, ok := s.latencyCache[key]
	s.latencyMu.Unlock()

	address := entry.address
	if !ok || address == "" || time.Now().After(entry.expires) {
		resolved, err := s.ResolveVMRDPAddress(vmName, networkName)
		if err != nil {
			return nil, err
		}
		address = resolved
		s.latencyMu.Lock()
		s.latencyCache[key] = latencyEntry{address: address, expires: time.Now().Add(latencyAddressTTL)}
		s.latencyMu.Unlock()
	}

	started := time.Now()
	conn, err := net.DialTimeout("tcp", address, 3*time.Second)
	elapsed := time.Since(started)
	if err != nil {
		// 地址可能已经过期（虚拟机重启后换了 IP），清掉缓存下次重新解析。
		s.latencyMu.Lock()
		delete(s.latencyCache, key)
		s.latencyMu.Unlock()
		return nil, fmt.Errorf("无法连接远程桌面端口 %s: %w", address, err)
	}
	_ = conn.Close()

	return &hyperv.VMLatency{
		Address:      address,
		Milliseconds: float64(elapsed.Microseconds()) / 1000,
	}, nil
}
