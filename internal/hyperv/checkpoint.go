package hyperv

import (
	"context"
	"fmt"
	"strings"
)

// Checkpoint 是虚拟机的一个快照（检查点）。
type Checkpoint struct {
	Name        string `json:"name"`
	ID          string `json:"id"`
	Description string `json:"description,omitempty"`
	ParentName  string `json:"parentName,omitempty"`
	CreatedAt   string `json:"createdAt,omitempty"`
	IsCurrent   bool   `json:"isCurrent"`
}

// CheckpointRequest 是创建、恢复或删除快照的参数。
type CheckpointRequest struct {
	VMName string `json:"vmName"`
	// Action: create | restore | delete
	Action string `json:"action"`
	Name   string `json:"name,omitempty"`
	// Description 仅在创建时使用。
	Description string `json:"description,omitempty"`
}

const listCheckpointsScript = `
$vm = Get-VM -Name $opts.name -ErrorAction Stop
$items = @()
foreach ($cp in @(Get-VMCheckpoint -VMName $vm.Name -ErrorAction SilentlyContinue | Sort-Object CreationTime -Descending)) {
  $items += [ordered]@{
    name = "$($cp.Name)"
    id = "$($cp.Id)"
    description = "$($cp.Description)"
    parentName = "$($cp.ParentName)"
    createdAt = if ($cp.CreationTime) { $cp.CreationTime.ToString("o") } else { "" }
    isCurrent = [bool]$cp.IsCurrent
  }
}
Write-HvResult @($items)
`

const checkpointActionScript = `
$vmName = "$($opts.vmName)"
$action = "$($opts.action)"
$name = "$($opts.name)"
$vm = Get-VM -Name $vmName -ErrorAction Stop
switch ($action) {
  'create' {
    if (-not $name) { throw "快照名称不能为空" }
    $existing = Get-VMCheckpoint -VMName $vmName -ErrorAction SilentlyContinue | Where-Object { $_.Name -eq $name }
    if ($existing) { throw ("已存在同名快照「{0}」，请换一个名称" -f $name) }
    $created = if ($opts.description) {
      New-VMCheckpoint -VMName $vmName -Name $name -Description "$($opts.description)" -ErrorAction Stop
    } else {
      New-VMCheckpoint -VMName $vmName -Name $name -ErrorAction Stop
    }
    Write-HvResult ([ordered]@{ name = "$($created.Name)"; id = "$($created.Id)" })
  }
  'restore' {
    if (-not $name) { throw "请选择要恢复的快照" }
    $cp = Get-VMCheckpoint -VMName $vmName -ErrorAction Stop | Where-Object { $_.Name -eq $name } | Select-Object -First 1
    if (-not $cp) { throw ("找不到快照「{0}」" -f $name) }
    if ($vm.State -eq 'Running') { throw "恢复快照前需要先关闭虚拟机" }
    Restore-VMCheckpoint -VMName $vmName -Name $name -Confirm:$false -ErrorAction Stop
    Write-HvResult ([ordered]@{ name = $name; restored = $true })
  }
  'delete' {
    if (-not $name) { throw "请选择要删除的快照" }
    $cp = Get-VMCheckpoint -VMName $vmName -ErrorAction Stop | Where-Object { $_.Name -eq $name } | Select-Object -First 1
    if (-not $cp) { throw ("找不到快照「{0}」" -f $name) }
    Remove-VMCheckpoint -VMName $vmName -Name $name -Confirm:$false -ErrorAction Stop
    Write-HvResult ([ordered]@{ name = $name; deleted = $true })
  }
  default { throw ("未知的快照操作：{0}" -f $action) }
}
`

// ListCheckpoints 返回虚拟机的全部快照，按创建时间倒序。
func (c *Client) ListCheckpoints(ctx context.Context, vmName string) ([]Checkpoint, error) {
	name := strings.TrimSpace(vmName)
	if name == "" {
		return nil, fmt.Errorf("虚拟机名称不能为空")
	}
	var items []Checkpoint
	if err := c.run(ctx, listCheckpointsScript, map[string]any{"name": name}, &items); err != nil {
		return nil, err
	}
	if items == nil {
		items = []Checkpoint{}
	}
	return items, nil
}

// ApplyCheckpoint 创建、恢复或删除一个快照。
func (c *Client) ApplyCheckpoint(ctx context.Context, req CheckpointRequest) error {
	req.VMName = strings.TrimSpace(req.VMName)
	req.Name = strings.TrimSpace(req.Name)
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	if req.VMName == "" {
		return fmt.Errorf("虚拟机名称不能为空")
	}
	switch req.Action {
	case "create":
		if req.Name == "" {
			return fmt.Errorf("快照名称不能为空")
		}
		if len(req.Name) > 100 {
			return fmt.Errorf("快照名称不能超过 100 个字符")
		}
	case "restore", "delete":
		if req.Name == "" {
			return fmt.Errorf("请选择要操作的快照")
		}
	default:
		return fmt.Errorf("未知的快照操作：%s", req.Action)
	}
	return c.run(ctx, checkpointActionScript, map[string]any{
		"vmName":      req.VMName,
		"action":      req.Action,
		"name":        req.Name,
		"description": req.Description,
	}, nil)
}
