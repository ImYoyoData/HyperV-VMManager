package hyperv

import (
	"context"
	"errors"
	"strings"
)

// GuestCredential 是连接虚拟机内部 PowerShell Direct 所需的账号。
// 密码只通过子进程环境变量传递，不会写进临时脚本。
type GuestCredential struct {
	VMName   string `json:"vmName"`
	Username string `json:"username"`
	Password string `json:"password"`
	Domain   string `json:"domain,omitempty"`
}

type guestDHCPAddress struct {
	InterfaceAlias string `json:"interfaceAlias"`
	IP             string `json:"ip"`
}

type guestDHCPResult struct {
	VMName    string             `json:"vmName"`
	Addresses []guestDHCPAddress `json:"addresses"`
}

const configureGuestDHCPScript = `
$vmName = "$($opts.vmName)"
$user = "$($opts.username)"
$domain = "$($opts.domain)"
$password = "$($opts.password)"
if ($domain) { $user = "$domain\$user" }

$vm = Get-VM -Name $vmName -ErrorAction Stop
if ("$($vm.State)" -ne 'Running') {
  throw "虚拟机当前是「$($vm.State)」，请先启动并登录系统，再设置自动获取 IP。"
}

$secure = ConvertTo-SecureString $password -AsPlainText -Force
$credential = New-Object System.Management.Automation.PSCredential($user, $secure)

$guestScript = {
  $ErrorActionPreference = 'Stop'
  $adapters = @(Get-NetAdapter -ErrorAction SilentlyContinue | Where-Object {
    $_.Status -eq 'Up' -and $_.InterfaceDescription -notmatch 'Loopback'
  })
  if ($adapters.Count -eq 0) {
    throw '虚拟机里没有已启用的网卡，请确认虚拟机已登录系统。'
  }
  foreach ($adapter in $adapters) {
    # 只删除手工配置的静态 IPv4，保留 APIPA 和其他地址。
    $static = @(Get-NetIPAddress -InterfaceIndex $adapter.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue |
      Where-Object { $_.PrefixOrigin -eq 'Manual' })
    foreach ($address in $static) {
      Remove-NetIPAddress -InterfaceIndex $adapter.ifIndex -IPAddress $address.IPAddress -PrefixLength $address.PrefixLength -Confirm:$false -ErrorAction SilentlyContinue
    }
    Set-NetIPInterface -InterfaceIndex $adapter.ifIndex -Dhcp Enabled -ErrorAction Stop
    Set-DnsClientServerAddress -InterfaceIndex $adapter.ifIndex -ResetServerAddresses -ErrorAction SilentlyContinue
  }
  ipconfig /renew | Out-Null
  Start-Sleep -Seconds 2
  $items = @(Get-NetIPConfiguration -ErrorAction SilentlyContinue | Where-Object {
    $_.IPv4Address -and $_.InterfaceAlias -notlike '*Loopback*'
  })
  @($items | ForEach-Object {
    [ordered]@{
      interfaceAlias = "$($_.InterfaceAlias)"
      ip = "$($_.IPv4Address.IPAddress)"
    }
  })
}

try {
  $addresses = @(Invoke-Command -VMName $vmName -Credential $credential -ScriptBlock $guestScript -ErrorAction Stop)
} catch {
  throw "无法进入虚拟机执行 PowerShell Direct：$($_.Exception.Message)。请确认虚拟机是 Windows、已登录，并且账号有管理员权限。"
}
Write-HvResult ([ordered]@{ vmName = $vmName; addresses = @($addresses) })
`

// ConfigureGuestDHCP 通过 PowerShell Direct 把虚拟机内的网卡改为自动获取 IP。
// 需要虚拟机正在运行，并且来宾系统是 Windows、账号具备管理员权限。
func (c *Client) ConfigureGuestDHCP(ctx context.Context, cred GuestCredential) (*GuestDHCPResult, error) {
	cred.VMName = strings.TrimSpace(cred.VMName)
	cred.Username = strings.TrimSpace(cred.Username)
	cred.Domain = strings.TrimSpace(cred.Domain)
	if cred.VMName == "" {
		return nil, errors.New("虚拟机名称不能为空")
	}
	if cred.Username == "" {
		return nil, errors.New("虚拟机账号不能为空")
	}
	if cred.Password == "" {
		return nil, errors.New("虚拟机密码不能为空，请先在“账号”里保存密码")
	}

	var raw guestDHCPResult
	if err := c.run(ctx, configureGuestDHCPScript, cred, &raw); err != nil {
		return nil, err
	}
	result := &GuestDHCPResult{
		VMName:    raw.VMName,
		Addresses: make([]GuestDHCPAddress, 0, len(raw.Addresses)),
	}
	for _, item := range raw.Addresses {
		result.Addresses = append(result.Addresses, GuestDHCPAddress{
			InterfaceAlias: item.InterfaceAlias,
			IP:             item.IP,
		})
	}
	if result.VMName == "" {
		result.VMName = cred.VMName
	}
	return result, nil
}

// GuestDHCPResult 是虚拟机内切换 DHCP 后读到的地址。
type GuestDHCPResult struct {
	VMName    string             `json:"vmName"`
	Addresses []GuestDHCPAddress `json:"addresses"`
}

// GuestDHCPAddress 是虚拟机内某块网卡获取到的 IP。
type GuestDHCPAddress struct {
	InterfaceAlias string `json:"interfaceAlias"`
	IP             string `json:"ip"`
}
