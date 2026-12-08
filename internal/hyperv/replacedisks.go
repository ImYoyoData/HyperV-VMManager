package hyperv

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// replaceDisksScript 用源虚拟机的硬盘文件覆盖目标虚拟机的硬盘文件。
//
// 不改变目标虚拟机的名称、内存、网络等配置，只替换硬盘内容，因此不需要
// 导出/导入整个虚拟机。要求两台机器都关机、代数相同、硬盘数量与格式一致，
// 并且目标机没有检查点（检查点会引用旧硬盘，直接覆盖会让配置失效）。
//
// 覆盖前先把源盘复制到目标目录的临时文件，再逐个备份旧盘并替换；
// 任何一步失败都会尝试恢复旧盘，避免目标虚拟机变成没有硬盘的状态。
const replaceDisksScript = `
$src = Get-VM -Name $opts.sourceName -ErrorAction Stop
$dst = Get-VM -Name $opts.targetName -ErrorAction Stop
if ("$($src.Id)" -eq "$($dst.Id)") { throw '源虚拟机和目标虚拟机不能是同一台' }
if ($src.State -ne 'Off') { throw "源虚拟机 '$($src.Name)' 正在运行（状态=$($src.State)），请先关机再复制硬盘" }
if ($dst.State -ne 'Off') { throw "目标虚拟机 '$($dst.Name)' 正在运行（状态=$($dst.State)），请先关机再覆盖硬盘" }
if ([int]$src.Generation -ne [int]$dst.Generation) {
  throw "两台虚拟机的代数不同（源机第 $($src.Generation) 代，目标机第 $($dst.Generation) 代），不能直接覆盖硬盘"
}
if (@(Get-VMSnapshot -VMName $dst.Name -ErrorAction SilentlyContinue).Count -gt 0) {
  throw '目标虚拟机存在检查点，请先删除检查点再覆盖硬盘'
}

$srcDisks = @(Get-VMHardDiskDrive -VM $src | Sort-Object ControllerNumber, ControllerLocation)
$dstDisks = @(Get-VMHardDiskDrive -VM $dst | Sort-Object ControllerNumber, ControllerLocation)
if ($srcDisks.Count -eq 0) { throw '源虚拟机没有虚拟硬盘' }
if ($srcDisks.Count -ne $dstDisks.Count) {
  throw "两台虚拟机的硬盘数量不同（源机 $($srcDisks.Count) 块，目标机 $($dstDisks.Count) 块），不能直接覆盖"
}

$needBytes = 0
$pairs = @()
for ($i = 0; $i -lt $srcDisks.Count; $i++) {
  $s = $srcDisks[$i]
  $d = $dstDisks[$i]
  if (-not $s.Path -or -not (Test-Path -LiteralPath $s.Path)) { throw "源硬盘文件不存在：$($s.Path)" }
  if (-not $d.Path -or -not (Test-Path -LiteralPath $d.Path)) { throw "目标硬盘文件不存在：$($d.Path)" }
  $srcVhd = Get-VHD -Path $s.Path -ErrorAction SilentlyContinue
  if ($srcVhd -and $srcVhd.ParentPath) {
    throw "源硬盘是差异磁盘（$($s.Path)），不能直接覆盖；请先合并父盘或使用完整复制克隆"
  }
  $dstVhd = Get-VHD -Path $d.Path -ErrorAction SilentlyContinue
  if ($dstVhd -and $dstVhd.ParentPath) {
    throw "目标硬盘是差异磁盘（$($d.Path)），不能直接覆盖"
  }
  $srcExt = [IO.Path]::GetExtension($s.Path).ToLowerInvariant()
  $dstExt = [IO.Path]::GetExtension($d.Path).ToLowerInvariant()
  if ($srcExt -ne $dstExt) {
    throw "第 $($i + 1) 块硬盘的格式不同（$srcExt / $dstExt），不能直接覆盖"
  }
  $srcFull = (Resolve-Path -LiteralPath $s.Path).Path
  $dstFull = (Resolve-Path -LiteralPath $d.Path).Path
  if ($srcFull -eq $dstFull) { throw '源硬盘和目标硬盘是同一个文件' }
  $needBytes += (Get-Item -LiteralPath $s.Path).Length
  $pairs += [ordered]@{ source = $srcFull; target = $dstFull }
}
if ($needBytes -lt 1GB) { $needBytes = 1GB }
Assert-HvFreeSpace $dstDisks[0].Path ($needBytes + 1GB) '覆盖硬盘'

$stamp = Get-Date -Format 'yyyyMMddHHmmss'
$copied = @()
for ($i = 0; $i -lt $pairs.Count; $i++) {
  $p = $pairs[$i]
  $tmp = "$($p.target).incoming-$stamp"
  Copy-Item -LiteralPath $p.source -Destination $tmp -Force -ErrorAction Stop
  $copied += $tmp
}

$backup = @()
try {
  for ($i = 0; $i -lt $pairs.Count; $i++) {
    $p = $pairs[$i]
    $bak = "$($p.target).old-$stamp"
    Move-Item -LiteralPath $p.target -Destination $bak -Force -ErrorAction Stop
    $backup += $bak
    Move-Item -LiteralPath $copied[$i] -Destination $p.target -Force -ErrorAction Stop
  }
} catch {
  $err = $_.Exception.Message
  # 回滚：把已经替换进去的新文件删掉，把旧盘移回原位。
  for ($i = 0; $i -lt $pairs.Count; $i++) {
    $p = $pairs[$i]
    $bak = "$($p.target).old-$stamp"
    if (Test-Path -LiteralPath $bak) {
      if (Test-Path -LiteralPath $p.target) { Remove-Item -LiteralPath $p.target -Force -ErrorAction SilentlyContinue }
      Move-Item -LiteralPath $bak -Destination $p.target -Force -ErrorAction SilentlyContinue
    }
  }
  foreach ($tmp in $copied) {
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue }
  }
  throw "覆盖硬盘失败，已尝试恢复原来的硬盘：$err"
}

if ([bool]$opts.deleteOldDisks) {
  foreach ($bak in $backup) {
    if (Test-Path -LiteralPath $bak) { Remove-Item -LiteralPath $bak -Force -ErrorAction SilentlyContinue }
  }
}

Write-HvResult ([ordered]@{
  name = "$($dst.Name)"
  disks = $pairs.Count
  deletedOldDisks = [bool]$opts.deleteOldDisks
})
`

// ReplaceDisks 用源虚拟机的硬盘覆盖目标虚拟机的硬盘，保留目标机配置。
func (c *Client) ReplaceDisks(ctx context.Context, req ReplaceDisksRequest, progress ProgressFunc) error {
	req.SourceName = strings.TrimSpace(req.SourceName)
	req.TargetName = strings.TrimSpace(req.TargetName)
	if req.SourceName == "" {
		return errors.New("请选择源虚拟机")
	}
	if req.TargetName == "" {
		return errors.New("目标虚拟机不能为空")
	}
	if err := ValidateName(req.SourceName); err != nil {
		return fmt.Errorf("源虚拟机名称无效: %w", err)
	}
	if err := ValidateName(req.TargetName); err != nil {
		return fmt.Errorf("目标虚拟机名称无效: %w", err)
	}
	if strings.EqualFold(req.SourceName, req.TargetName) {
		return errors.New("源虚拟机和目标虚拟机不能是同一台")
	}

	report(progress, 5, "校验源机和目标机")
	report(progress, 10, "复制源机硬盘并覆盖目标机（时间取决于硬盘大小）")
	opts := map[string]any{
		"sourceName":     req.SourceName,
		"targetName":     req.TargetName,
		"deleteOldDisks": req.DeleteOldDisks,
	}
	var result struct {
		Name            string `json:"name"`
		Disks           int    `json:"disks"`
		DeletedOldDisks bool   `json:"deletedOldDisks"`
	}
	if err := c.run(ctx, replaceDisksScript, opts, &result); err != nil {
		return err
	}
	report(progress, 100, "硬盘覆盖完成")
	return nil
}
