package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"hypervvmmanager/internal/hyperv"
)

// SetVMNetworkDHCP 让虚拟机内部的 Windows 网卡切换为自动获取 IP。
// 使用已保存的虚拟机账号，通过 PowerShell Direct 在来宾系统里执行，
// 适用于克隆后仍保留源虚拟机静态 IP 的情况。
func (s *HyperVService) SetVMNetworkDHCP(vmName string) (*hyperv.GuestDHCPResult, error) {
	vmName = strings.TrimSpace(vmName)
	if vmName == "" {
		return nil, errors.New("虚拟机名称不能为空")
	}
	secret, err := s.GetVMCredential(vmName)
	if err != nil {
		return nil, fmt.Errorf("请先在“账号”里保存这台虚拟机的 Windows 账号密码：%w", err)
	}
	if secret.Password == "" {
		return nil, errors.New("保存的虚拟机密码为空，请重新保存一次账号密码")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	result, err := s.currentClient().ConfigureGuestDHCP(ctx, hyperv.GuestCredential{
		VMName:   vmName,
		Username: secret.Username,
		Password: secret.Password,
		Domain:   secret.Domain,
	})
	if err != nil {
		return nil, err
	}

	// 虚拟机 IP 可能变了，清掉延迟探测缓存，并稍后重新对账端口转发。
	s.latencyMu.Lock()
	for key := range s.latencyCache {
		if strings.HasPrefix(key, vmName+"|") {
			delete(s.latencyCache, key)
		}
	}
	s.latencyMu.Unlock()
	go func() {
		time.Sleep(5 * time.Second)
		s.reconcilePortForwards(context.Background(), true)
	}()

	return result, nil
}
