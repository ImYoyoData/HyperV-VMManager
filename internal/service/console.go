package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// consolePort 是虚拟机远程桌面（RDP）的默认端口。
// 固定 3389 避免这个接口被当成任意端口扫描器使用。
const consolePort = 3389

// ResolveVMRDPAddress 返回可以直接连接的虚拟机 RDP 地址（host:port）。
// 只有运行中、且拿到 IPv4 的虚拟机才可连接；networkName 非空时按虚拟交换机筛选网卡，
// 便于多网卡虚拟机选择正确的内网地址。
func (s *HyperVService) ResolveVMRDPAddress(vmName, networkName string) (string, error) {
	vmName = strings.TrimSpace(vmName)
	if vmName == "" {
		return "", errors.New("虚拟机名称不能为空")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	vm, err := s.currentClient().GetVM(ctx, vmName)
	if err != nil {
		return "", err
	}
	// 暂停的虚拟机不处理网络输入，RDP 一定连不上；Saved 状态同理。
	// 这里只放行 Running，避免预检通过后卡在 TCP 连接超时。
	if vm.State != "Running" {
		return "", fmt.Errorf("虚拟机当前是「%s」，启动并登录后才能在浏览器里打开桌面", vm.State)
	}
	candidates := collectVMIPv4ForNetwork(*vm, networkName)
	if len(candidates) == 0 {
		if strings.TrimSpace(networkName) != "" {
			return "", fmt.Errorf("虚拟机正在运行，但网卡「%s」暂时没有 IPv4 地址；请确认虚拟机内已开启远程桌面并启用集成服务", networkName)
		}
		return "", errors.New("虚拟机正在运行，但暂时没有 IPv4 地址；请确认虚拟机内已联网并启用集成服务")
	}
	address := net.JoinHostPort(candidates[0], fmt.Sprint(consolePort))
	// 缓存解析结果供延迟探测复用，避免每 3 秒跑一次 PowerShell。
	s.latencyMu.Lock()
	s.latencyCache[vmName+"|"+networkName] = latencyEntry{address: address, expires: time.Now().Add(latencyAddressTTL)}
	s.latencyMu.Unlock()
	return address, nil
}
