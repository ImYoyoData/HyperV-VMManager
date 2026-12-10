// Package vault 保存每台虚拟机的远程桌面账号密码。
//
// Hyper-V 本身不会保存来宾系统的账号密码，因此凭据由管理服务保存：
//   - 密码用 Windows DPAPI 加密后落盘（非 Windows 平台退化为 base64，仅用于开发）；
//   - 文件权限 0600，只允许当前用户读取；
//   - 网页端登录后按虚拟机名称读取，用于自动填表与自动登录。
package vault

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Credential 是一条按虚拟机保存的登录凭据。
// Password 字段存的是加密后的字符串，不会直接以明文写盘。
type Credential struct {
	VMName    string `json:"vmName"`
	Username  string `json:"username"`
	Domain    string `json:"domain,omitempty"`
	Password  string `json:"password,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// View 是可安全返回给前端展示的凭据摘要（不含密码）。
type View struct {
	VMName      string `json:"vmName"`
	Username    string `json:"username"`
	Domain      string `json:"domain,omitempty"`
	HasPassword bool   `json:"hasPassword"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
}

// Secret 是解密后的完整凭据，只在自动登录时通过已鉴权的接口返回。
type Secret struct {
	VMName   string `json:"vmName"`
	Username string `json:"username"`
	Domain   string `json:"domain,omitempty"`
	Password string `json:"password,omitempty"`
}

type storeFile struct {
	Version int          `json:"version"`
	Items   []Credential `json:"items"`
}

// Store 负责凭据文件的读写。
type Store struct {
	mu    sync.RWMutex
	path  string
	items map[string]Credential
}

// NewStore 打开（或创建）凭据文件。
func NewStore(path string) (*Store, error) {
	store := &Store{
		path:  path,
		items: map[string]Credential{},
	}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var file storeFile
	if err := json.Unmarshal(data, &file); err != nil {
		// 凭据文件损坏时不要让整个应用起不来：改名为 .corrupt，重新开始。
		_ = os.Rename(s.path, s.path+".corrupt")
		return nil
	}
	for _, item := range file.Items {
		item.VMName = strings.TrimSpace(item.VMName)
		if item.VMName == "" {
			continue
		}
		s.items[item.VMName] = item
	}
	return nil
}

// List 返回所有凭据摘要，按虚拟机名排序。
func (s *Store) List() []View {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.items))
	for name := range s.items {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		return strings.ToLower(names[i]) < strings.ToLower(names[j])
	})
	views := make([]View, 0, len(names))
	for _, name := range names {
		views = append(views, viewOf(s.items[name]))
	}
	return views
}

// Get 返回解密后的完整凭据。
func (s *Store) Get(vmName string) (Secret, bool) {
	vmName = strings.TrimSpace(vmName)
	s.mu.RLock()
	item, ok := s.items[vmName]
	s.mu.RUnlock()
	if !ok {
		return Secret{}, false
	}
	password, err := unprotectSecret(item.Password)
	if err != nil {
		// 解密失败（例如换了 Windows 用户）时仍然返回账号，密码留空，
		// 前端会要求重新输入并覆盖旧密码。
		password = ""
	}
	// 旧版本用“当前用户”范围加密，开机计划任务以 SYSTEM 运行时无法解密。
	// 用户第一次读取时自动改成“本机”范围，之后后台服务也能自动登录。
	if err == nil && password != "" && strings.HasPrefix(item.Password, "dpapi:") {
		if encrypted, encryptErr := protectSecret(password); encryptErr == nil && encrypted != "" {
			s.mu.Lock()
			current, exists := s.items[item.VMName]
			if exists && current.Password == item.Password {
				current.Password = encrypted
				s.items[item.VMName] = current
				if persistErr := s.persistLocked(); persistErr != nil {
					current.Password = item.Password
					s.items[item.VMName] = current
				}
			}
			s.mu.Unlock()
		}
	}
	return Secret{
		VMName:   item.VMName,
		Username: item.Username,
		Domain:   item.Domain,
		Password: password,
	}, true
}

// Save 保存或更新凭据。password 为空表示保留原密码，便于只改用户名/域。
func (s *Store) Save(vmName, username, domain, password string) (View, error) {
	vmName = strings.TrimSpace(vmName)
	username = strings.TrimSpace(username)
	domain = strings.TrimSpace(domain)
	if vmName == "" {
		return View{}, errors.New("虚拟机名称不能为空")
	}
	if username == "" {
		return View{}, errors.New("用户名不能为空")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	previous, hadPrevious := s.items[vmName]
	item := previous
	item.VMName = vmName
	item.Username = username
	item.Domain = domain
	item.UpdatedAt = time.Now().Format(time.RFC3339)
	if password != "" {
		encrypted, err := protectSecret(password)
		if err != nil {
			return View{}, err
		}
		item.Password = encrypted
	}
	if item.Password == "" {
		return View{}, errors.New("首次保存凭据时需要填写密码")
	}
	s.items[vmName] = item
	if err := s.persistLocked(); err != nil {
		if hadPrevious {
			s.items[vmName] = previous
		} else {
			delete(s.items, vmName)
		}
		return View{}, err
	}
	return viewOf(item), nil
}

// Copy 把源虚拟机的凭据复制到目标虚拟机。
// 直接复制加密后的密码，不经过解密，避免因为 DPAPI 解密失败而丢掉密码。
func (s *Store) Copy(source, target string) (bool, error) {
	source = strings.TrimSpace(source)
	target = strings.TrimSpace(target)
	if source == "" || target == "" || strings.EqualFold(source, target) {
		return false, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	item, ok := s.items[source]
	if !ok {
		return false, nil
	}
	copied := item
	copied.VMName = target
	copied.UpdatedAt = time.Now().Format(time.RFC3339)
	previous, hadPrevious := s.items[target]
	s.items[target] = copied
	if err := s.persistLocked(); err != nil {
		if hadPrevious {
			s.items[target] = previous
		} else {
			delete(s.items, target)
		}
		return false, err
	}
	return true, nil
}

// Rename 把源虚拟机的凭据迁移到新名称。
//
// 虚拟机改名后如果仍按旧名称保存，网页端会认为新名称没有保存过密码，
// 用户就会看到账号密码“丢失”。这里直接移动加密后的记录，不经过解密，
// 避免因为 DPAPI 解密失败而丢掉密码。
// 目标名称已有凭据时不覆盖，返回 false，避免误伤另一台虚拟机的账号。
func (s *Store) Rename(oldName, newName string) (bool, error) {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" || newName == "" || strings.EqualFold(oldName, newName) {
		return false, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	item, ok := s.items[oldName]
	if !ok {
		return false, nil
	}
	if _, exists := s.items[newName]; exists {
		return false, nil
	}

	moved := item
	moved.VMName = newName
	moved.UpdatedAt = time.Now().Format(time.RFC3339)
	s.items[newName] = moved
	delete(s.items, oldName)
	if err := s.persistLocked(); err != nil {
		delete(s.items, newName)
		s.items[oldName] = item
		return false, err
	}
	return true, nil
}

// Remove 删除一台虚拟机的凭据。
func (s *Store) Remove(vmName string) error {
	vmName = strings.TrimSpace(vmName)
	s.mu.Lock()
	defer s.mu.Unlock()
	previous, ok := s.items[vmName]
	if !ok {
		return nil
	}
	delete(s.items, vmName)
	if err := s.persistLocked(); err != nil {
		s.items[vmName] = previous
		return err
	}
	return nil
}

func (s *Store) persistLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	names := make([]string, 0, len(s.items))
	for name := range s.items {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		return strings.ToLower(names[i]) < strings.ToLower(names[j])
	})
	file := storeFile{Version: 1, Items: make([]Credential, 0, len(names))}
	for _, name := range names {
		file.Items = append(file.Items, s.items[name])
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func viewOf(item Credential) View {
	return View{
		VMName:      item.VMName,
		Username:    item.Username,
		Domain:      item.Domain,
		HasPassword: item.Password != "",
		UpdatedAt:   item.UpdatedAt,
	}
}
