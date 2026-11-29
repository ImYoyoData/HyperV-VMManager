// Package portforward 保存宿主机端口转发规则。
// 规则可以绑定到虚拟机，由后台任务定期读取虚拟机当前 IPv4 并更新
// Windows portproxy，因此虚拟机 DHCP/动态地址变化后转发仍然指向正确地址。
package portforward

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// 规则运行状态。
const (
	StateApplied = "applied" // 已写入宿主机 portproxy
	StateWaiting = "waiting" // 等待虚拟机启动或获取 IP
	StateError   = "error"   // 配置或写入失败
)

// Rule 是一条端口转发规则。
// VMName 为空时使用 InternalIPAddress（固定目标）；否则目标 IP 跟随虚拟机。
// NetworkName 可选：多网卡虚拟机可以指定跟随哪块虚拟交换机上的网卡。
type Rule struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Enabled           bool   `json:"enabled"`
	VMName            string `json:"vmName,omitempty"`
	NetworkName       string `json:"networkName,omitempty"`
	InternalIPAddress string `json:"internalIPAddress,omitempty"`
	Protocol          string `json:"protocol"`
	ExternalPort      int    `json:"externalPort"`
	InternalPort      int    `json:"internalPort"`
	Note              string `json:"note,omitempty"`
	CreatedAt         string `json:"createdAt,omitempty"`
	UpdatedAt         string `json:"updatedAt,omitempty"`
}

// Status 是规则的运行状态。
type Status struct {
	State     string `json:"state"`
	TargetIP  string `json:"targetIP,omitempty"`
	VMState   string `json:"vmState,omitempty"`
	Message   string `json:"message,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// Store 把规则持久化到 JSON 文件。
type Store struct {
	mu    sync.RWMutex
	path  string
	rules []Rule
}

// NewStore 打开（或创建）规则文件。文件不存在或损坏时返回空规则集，
// 保存时的错误会通过 Put 返回。
func NewStore(path string) *Store {
	store := &Store{path: path, rules: []Rule{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return store
	}
	var rules []Rule
	if err := json.Unmarshal(data, &rules); err != nil {
		return store
	}
	if rules == nil {
		rules = []Rule{}
	}
	store.rules = rules
	return store
}

// List 返回规则副本。
func (s *Store) List() []Rule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rules := make([]Rule, len(s.rules))
	copy(rules, s.rules)
	return rules
}

// Put 覆盖保存全部规则。
func (s *Store) Put(rules []Rule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.rules = append([]Rule(nil), rules...)
	return nil
}

// Normalize 清理单条规则的字段：协议统一为 TCP，绑定虚拟机时忽略固定 IP。
func Normalize(rule Rule) Rule {
	rule.ID = strings.TrimSpace(rule.ID)
	rule.Name = strings.TrimSpace(rule.Name)
	rule.VMName = strings.TrimSpace(rule.VMName)
	rule.NetworkName = strings.TrimSpace(rule.NetworkName)
	rule.InternalIPAddress = strings.TrimSpace(rule.InternalIPAddress)
	rule.Note = strings.TrimSpace(rule.Note)
	rule.Protocol = strings.ToUpper(strings.TrimSpace(rule.Protocol))
	if rule.Protocol == "" {
		rule.Protocol = "TCP"
	}
	if rule.VMName != "" {
		rule.InternalIPAddress = ""
	} else {
		rule.NetworkName = ""
	}
	return rule
}

// Validate 校验全部规则：端口范围、TCP 协议、目标、外部端口唯一。
func Validate(rules []Rule) error {
	seenPorts := map[int]string{}
	for _, rule := range rules {
		if strings.TrimSpace(rule.ID) == "" {
			return errors.New("端口转发规则 ID 不能为空")
		}
		if rule.Protocol != "TCP" {
			return errors.New("当前端口转发只支持 TCP")
		}
		if rule.ExternalPort < 1 || rule.ExternalPort > 65535 {
			return fmt.Errorf("规则「%s」的宿主机端口必须在 1 到 65535 之间", rule.Name)
		}
		if rule.InternalPort < 1 || rule.InternalPort > 65535 {
			return fmt.Errorf("规则「%s」的目标端口必须在 1 到 65535 之间", rule.Name)
		}
		if rule.VMName == "" {
			if net.ParseIP(rule.InternalIPAddress).To4() == nil {
				return fmt.Errorf("规则「%s」需要选择虚拟机或填写有效的目标 IPv4 地址", rule.Name)
			}
		}
		if other, ok := seenPorts[rule.ExternalPort]; ok {
			return fmt.Errorf("宿主机端口 %d 已被规则「%s」使用，请换一个端口", rule.ExternalPort, other)
		}
		seenPorts[rule.ExternalPort] = rule.Name
	}
	return nil
}

// NewID 生成规则 ID。
func NewID() string {
	buf := make([]byte, 5)
	_, _ = rand.Read(buf)
	return "pf-" + hex.EncodeToString(buf)
}

// Now 返回统一格式的时间字符串。
func Now() string { return time.Now().Format(time.RFC3339) }
