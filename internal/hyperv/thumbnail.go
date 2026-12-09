package hyperv

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
)

// vmThumbnailScript 通过 Hyper-V WMI 的 GetVirtualSystemThumbnailImage 读取
// 虚拟机控制台当前画面。返回的是原始 RGB565 数据，由 Go 转成 PNG。
//
// 这个方法不需要 RDP 会话，运行中的虚拟机即使没人打开远程桌面也能取到画面。
const vmThumbnailScript = `
$name = "$($opts.name)"
$vm = Get-WmiObject -Namespace root\virtualization\v2 -Class Msvm_ComputerSystem -Filter "ElementName='$($name.Replace("'", "''"))'" -ErrorAction Stop | Select-Object -First 1
if (-not $vm) { throw "找不到虚拟机：$name" }
if ([int]$vm.EnabledState -ne 2) { throw "虚拟机 '$name' 未在运行，无法读取画面" }
$settings = @($vm.GetRelated('Msvm_VirtualSystemSettingData')) | Where-Object { $_.VirtualSystemType -eq 'Microsoft:Hyper-V:System:Realized' } | Select-Object -First 1
if (-not $settings) { throw "无法读取虚拟机 '$name' 的设置" }
$vmms = Get-WmiObject -Namespace root\virtualization\v2 -Class Msvm_VirtualSystemManagementService -ErrorAction Stop | Select-Object -First 1
if (-not $vmms) { throw '无法连接 Hyper-V 管理服务' }
$in = $vmms.GetMethodParameters('GetVirtualSystemThumbnailImage')
$in['TargetSystem'] = $settings.Path.Path
$in['WidthPixels'] = [uint16]$opts.width
$in['HeightPixels'] = [uint16]$opts.height
$out = $vmms.InvokeMethod('GetVirtualSystemThumbnailImage', $in, $null)
$code = [uint32]$out.ReturnValue
if ($code -eq 4096) {
  $deadline = (Get-Date).AddSeconds(15)
  $state = 0
  do {
    Start-Sleep -Milliseconds 200
    $job = [WMI]$out.Job
    if ($null -eq $job) { break }
    $state = [int]$job.JobState
  } while (($state -eq 3 -or $state -eq 4) -and (Get-Date) -lt $deadline)
  if ($state -ne 7) { throw '生成虚拟机缩略图超时或失败' }
} elseif ($code -ne 0) {
  throw "读取虚拟机缩略图失败（代码 $code）"
}
$bytes = [byte[]]$out.ImageData
if (-not $bytes -or $bytes.Length -eq 0) { throw '虚拟机缩略图为空' }
Write-HvResult ([ordered]@{
  imageData = [Convert]::ToBase64String($bytes)
  width = [int]$opts.width
  height = [int]$opts.height
})
`

type vmThumbnailResult struct {
	ImageData string `json:"imageData"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
}

// VMThumbnail 读取虚拟机当前画面并返回 PNG 数据。
func (c *Client) VMThumbnail(ctx context.Context, name string, width, height int) ([]byte, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("虚拟机名称不能为空")
	}
	if width < 16 || width > 1024 || height < 16 || height > 1024 {
		return nil, errors.New("缩略图尺寸必须在 16 到 1024 之间")
	}
	opts := map[string]any{"name": name, "width": width, "height": height}
	var result vmThumbnailResult
	if err := c.run(ctx, vmThumbnailScript, opts, &result); err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(result.ImageData))
	if err != nil {
		return nil, fmt.Errorf("无法解析缩略图数据: %w", err)
	}
	if result.Width <= 0 || result.Height <= 0 {
		result.Width, result.Height = width, height
	}
	return rgb565ToPNG(raw, result.Width, result.Height)
}

// rgb565ToPNG 把 Hyper-V 返回的 16 位 RGB565 原始像素转换成 PNG。
// 每个像素两个字节，低字节在前；红色占高 5 位，绿色 6 位，蓝色 5 位。
func rgb565ToPNG(raw []byte, width, height int) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, errors.New("缩略图尺寸无效")
	}
	need := width * height * 2
	if len(raw) < need {
		return nil, fmt.Errorf("缩略图数据不完整：需要 %d 字节，实际 %d 字节", need, len(raw))
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		row := y * width
		for x := 0; x < width; x++ {
			offset := (row + x) * 2
			pixel := uint16(raw[offset]) | uint16(raw[offset+1])<<8
			r := (pixel >> 11) & 0x1F
			g := (pixel >> 5) & 0x3F
			b := pixel & 0x1F
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(r<<3 | r>>2),
				G: uint8(g<<2 | g>>4),
				B: uint8(b<<3 | b>>2),
				A: 255,
			})
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		return nil, fmt.Errorf("编码缩略图失败: %w", err)
	}
	return buffer.Bytes(), nil
}
