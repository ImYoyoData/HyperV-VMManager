package service

import (
	"errors"
	"strings"

	"hypervvmmanager/internal/vault"
)

// ListVMCredentials 返回已保存的虚拟机凭据摘要（不含密码）。
func (s *HyperVService) ListVMCredentials() []vault.View {
	if s.credentialVault == nil {
		return []vault.View{}
	}
	return s.credentialVault.List()
}

// GetVMCredential 返回一台虚拟机的完整凭据，供网页端自动登录使用。
func (s *HyperVService) GetVMCredential(vmName string) (*vault.Secret, error) {
	if s.credentialVault == nil {
		return nil, errors.New("凭据库尚未初始化")
	}
	vmName = strings.TrimSpace(vmName)
	if vmName == "" {
		return nil, errors.New("虚拟机名称不能为空")
	}
	secret, ok := s.credentialVault.Get(vmName)
	if !ok {
		return nil, errors.New("该虚拟机还没有保存账号密码")
	}
	return &secret, nil
}

// SaveVMCredential 保存一台虚拟机的账号密码。
// password 为空时保留原密码，方便只修改用户名或域。
func (s *HyperVService) SaveVMCredential(vmName, username, domain, password string) (*vault.View, error) {
	if s.credentialVault == nil {
		return nil, errors.New("凭据库尚未初始化")
	}
	view, err := s.credentialVault.Save(vmName, username, domain, password)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

// RemoveVMCredential 删除一台虚拟机的凭据。
func (s *HyperVService) RemoveVMCredential(vmName string) error {
	if s.credentialVault == nil {
		return nil
	}
	return s.credentialVault.Remove(vmName)
}

// migrateCredentials 把旧版“当前用户范围”加密的密码改成本机范围，
// 让开机后台服务（SYSTEM）也能解密并自动登录。
func (s *HyperVService) migrateCredentials() {
	if s.credentialVault == nil {
		return
	}
	for _, item := range s.credentialVault.List() {
		if item.HasPassword {
			_, _ = s.credentialVault.Get(item.VMName)
		}
	}
}
