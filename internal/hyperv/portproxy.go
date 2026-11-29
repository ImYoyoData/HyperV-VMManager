package hyperv

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
)

// PortProxyRule 是宿主机上一条 Windows portproxy（v4tov4）端口转发规则。
type PortProxyRule struct {
	Protocol          string `json:"protocol"`
	ExternalIPAddress string `json:"externalIPAddress"`
	ExternalPort      int    `json:"externalPort"`
	InternalIPAddress string `json:"internalIPAddress"`
	InternalPort      int    `json:"internalPort"`
}

// PortProxyRuleRequest 是一条要新增（或覆盖）的端口转发。
type PortProxyRuleRequest struct {
	Protocol          string `json:"protocol"`
	ExternalPort      int    `json:"externalPort"`
	InternalIPAddress string `json:"internalIPAddress"`
	InternalPort      int    `json:"internalPort"`
}

// ApplyPortProxyRequest 是批量更新端口转发的参数：
// 先删除 RemovePorts 中的外部端口，再写入 Rules。
type ApplyPortProxyRequest struct {
	Rules       []PortProxyRuleRequest `json:"rules"`
	RemovePorts []int                  `json:"removePorts"`
}

// portProxyFunctions 定义 portproxy 的读取与写入函数，供 NAT 与端口转发共用。
// 端口转发直接使用 netsh，不依赖 Hyper-V 模块。
const portProxyFunctions = `
function Get-HvPortProxyRules {
  $items = @()
  foreach ($line in @(netsh interface portproxy show v4tov4 2>$null)) {
    if ($line -match '^\s*(\d{1,3}(?:\.\d{1,3}){3})\s+(\d+)\s+(\d{1,3}(?:\.\d{1,3}){3})\s+(\d+)\s*$') {
      $items += [ordered]@{
        protocol = "TCP"
        externalIPAddress = "$($matches[1])"
        externalPort = [int]$matches[2]
        internalIPAddress = "$($matches[3])"
        internalPort = [int]$matches[4]
      }
    }
  }
  return @($items)
}
`

const listPortProxyScript = `
Write-HvResult @(Get-HvPortProxyRules)
`

const applyPortProxyScript = `
$rules = @($opts.rules)
$removePorts = @($opts.removePorts)
try { Start-Service iphlpsvc -ErrorAction SilentlyContinue } catch { }
$existing = @(Get-HvPortProxyRules)
foreach ($port in $removePorts) {
  $port = [int]$port
  if ($port -lt 1 -or $port -gt 65535) { continue }
  & netsh interface portproxy delete v4tov4 "listenaddress=0.0.0.0" "listenport=$port" 2>$null | Out-Null
  foreach ($entry in $existing) {
    if ([int]$entry.externalPort -ne $port) { continue }
    & netsh interface portproxy delete v4tov4 "listenaddress=$($entry.externalIPAddress)" "listenport=$port" 2>$null | Out-Null
  }
}
$applied = 0
foreach ($rule in $rules) {
  $port = [int]$rule.externalPort
  if ($port -lt 1 -or $port -gt 65535) { continue }
  $internalPort = [int]$rule.internalPort
  $internalIP = "$($rule.internalIPAddress)"
  & netsh interface portproxy delete v4tov4 "listenaddress=0.0.0.0" "listenport=$port" 2>$null | Out-Null
  foreach ($entry in $existing) {
    if ([int]$entry.externalPort -ne $port) { continue }
    & netsh interface portproxy delete v4tov4 "listenaddress=$($entry.externalIPAddress)" "listenport=$port" 2>$null | Out-Null
  }
  $output = & netsh interface portproxy add v4tov4 "listenaddress=0.0.0.0" "listenport=$port" "connectaddress=$internalIP" "connectport=$internalPort" 2>&1
  if ($LASTEXITCODE -ne 0) {
    throw ("端口 {0} 转发失败：{1}" -f $port, (($output | ForEach-Object { "$_" }) -join ' '))
  }
  $applied++
}
Write-HvResult ([ordered]@{ applied = $applied; removed = @($removePorts).Count })
`

// ListPortProxyRules 返回宿主机上全部 Windows portproxy 规则。
func (c *Client) ListPortProxyRules(ctx context.Context) ([]PortProxyRule, error) {
	var items []PortProxyRule
	if err := c.run(ctx, portProxyFunctions+listPortProxyScript, nil, &items); err != nil {
		return nil, err
	}
	if items == nil {
		items = []PortProxyRule{}
	}
	return items, nil
}

// ApplyPortProxyRules 批量更新 portproxy 规则。
func (c *Client) ApplyPortProxyRules(ctx context.Context, req ApplyPortProxyRequest) error {
	seen := map[int]bool{}
	for i := range req.Rules {
		rule := &req.Rules[i]
		rule.Protocol = strings.ToUpper(strings.TrimSpace(rule.Protocol))
		if rule.Protocol == "" {
			rule.Protocol = "TCP"
		}
		if rule.Protocol != "TCP" {
			return errors.New("当前端口转发使用 Windows portproxy，只支持 TCP")
		}
		if rule.ExternalPort < 1 || rule.ExternalPort > 65535 {
			return errors.New("宿主机外部端口必须在 1 到 65535 之间")
		}
		if rule.InternalPort < 1 || rule.InternalPort > 65535 {
			return errors.New("目标端口必须在 1 到 65535 之间")
		}
		ip := net.ParseIP(strings.TrimSpace(rule.InternalIPAddress)).To4()
		if ip == nil {
			return errors.New("目标 IP 必须是 IPv4 地址")
		}
		rule.InternalIPAddress = ip.String()
		if seen[rule.ExternalPort] {
			return fmt.Errorf("外部端口 %d 重复", rule.ExternalPort)
		}
		seen[rule.ExternalPort] = true
	}
	for _, port := range req.RemovePorts {
		if port < 1 || port > 65535 {
			return errors.New("要删除的外部端口必须在 1 到 65535 之间")
		}
	}
	if len(req.Rules) == 0 && len(req.RemovePorts) == 0 {
		return nil
	}
	return c.run(ctx, portProxyFunctions+applyPortProxyScript, req, nil)
}
