package hyperv

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// Client 封装对 Hyper-V PowerShell 模块的调用，固定操作本机。
// 应用只管理运行它的这台 Windows 主机，不再提供远程主机/WinRM 连接。
type Client struct{}

func NewClient() *Client { return &Client{} }

const createNoWindow = 0x08000000

// scriptPreamble 统一脚本的输入输出协议：
//   - 参数：环境变量 HV_OPTS，值为 base64(UTF-8 JSON)
//   - 结果：stdout，值为 base64(UTF-8 JSON)
//   - 错误：stdout，前缀 HVFAIL: + base64(UTF-8 错误消息)
//
// 使用 base64 是为了绕开 Windows PowerShell 5.1 的控制台代码页问题，
// 保证中文名称、中文错误消息都不会乱码。
const scriptPreamble = `$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$WarningPreference = 'SilentlyContinue'
$opts = $null
if ($env:HV_OPTS) {
  $opts = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($env:HV_OPTS)) | ConvertFrom-Json
}
function Write-HvResult($obj) {
  $json = ConvertTo-Json -InputObject $obj -Depth 12 -Compress
  $b64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($json))
  [Console]::Out.Write($b64)
}
function Write-HvError($msg) {
  $b64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes("$msg"))
  [Console]::Out.Write("HVFAIL:$b64")
}
function Assert-HvFreeSpace($path, $needBytes, $what) {
  $root = [IO.Path]::GetPathRoot($path)
  if (-not $root) { return }
  $letter = $root.Substring(0, 1)
  $drive = Get-PSDrive -Name $letter -ErrorAction SilentlyContinue
  if ($drive -and $null -ne $drive.Free -and $drive.Free -lt [int64]$needBytes) {
    throw ("目标磁盘 {0} 可用空间 {1:N1} GB，不足：{2} 至少需要 {3:N1} GB" -f $root, ($drive.Free / 1GB), $what, ([int64]$needBytes / 1GB))
  }
}
try {
`

const scriptFooter = `
} catch {
  Write-HvError $_.Exception.Message
  return
}
`

func buildScript(body string, withBOM bool) string {
	script := scriptPreamble + body + scriptFooter
	if withBOM {
		return "\uFEFF" + script
	}
	return script
}

func encodeOptions(opts any) (string, error) {
	if opts == nil {
		return "", nil
	}
	payload, err := json.Marshal(opts)
	if err != nil {
		return "", fmt.Errorf("无法序列化脚本参数: %w", err)
	}
	return base64.StdEncoding.EncodeToString(payload), nil
}

func parseOutput(raw string, out any) error {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "HVFAIL:") {
		message := strings.TrimPrefix(raw, "HVFAIL:")
		if decoded, decErr := base64.StdEncoding.DecodeString(message); decErr == nil {
			message = string(decoded)
		}
		if strings.TrimSpace(message) == "" {
			message = "Hyper-V 操作失败"
		}
		return errors.New(strings.TrimSpace(message))
	}
	if raw == "" || out == nil {
		return nil
	}
	payload, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return fmt.Errorf("无法解析 PowerShell 输出: %w", err)
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return fmt.Errorf("无法解析 PowerShell 返回的数据: %w", err)
	}
	return nil
}

// decodeConsoleText 把 Windows 控制台输出转换为 UTF-8。
// 中文 Windows 的控制台默认使用 GBK(936) 代码页，若直接当作 UTF-8
// 展示，中文错误消息会变成乱码。
func decodeConsoleText(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if utf8.ValidString(raw) {
		return raw
	}
	if decoded, err := simplifiedchinese.GBK.NewDecoder().String(raw); err == nil {
		return strings.TrimSpace(decoded)
	}
	return raw
}

// failureDetail 从 stdout / stderr 中提取可读的失败原因。
func failureDetail(stdout, stderr string) string {
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "HVFAIL:") {
			continue
		}
		message := strings.TrimPrefix(line, "HVFAIL:")
		if decoded, err := base64.StdEncoding.DecodeString(message); err == nil {
			if text := strings.TrimSpace(string(decoded)); text != "" {
				return text
			}
		}
	}
	return decodeConsoleText(stderr)
}

// run 在本机执行 PowerShell 脚本并解析结果。
func (c *Client) run(ctx context.Context, body string, opts any, out any) error {
	envValue, err := encodeOptions(opts)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp("", "hyperv-vmmanager-*.ps1")
	if err != nil {
		return fmt.Errorf("无法创建临时脚本: %w", err)
	}
	defer os.Remove(tmp.Name())

	// UTF-8 BOM 是 Windows PowerShell 5.1 正确识别 UTF-8 脚本的前提。
	if _, err := tmp.WriteString(buildScript(body, true)); err != nil {
		tmp.Close()
		return fmt.Errorf("无法写入临时脚本: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("无法关闭临时脚本: %w", err)
	}

	cmd := exec.CommandContext(ctx, "powershell.exe",
		"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", tmp.Name())
	cmd.Env = append(os.Environ(), "HV_OPTS="+envValue)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	if runErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if detail := failureDetail(stdout.String(), stderr.String()); detail != "" {
			return errors.New(detail)
		}
		return fmt.Errorf("PowerShell 执行失败: %w", runErr)
	}
	return parseOutput(stdout.String(), out)
}

// IsAdmin 判断当前进程是否具有管理员权限。
func IsAdmin() bool {
	cmd := exec.Command("net", "session")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd.Run() == nil
}

func startDetached(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd.Start()
}

// OpenTool 打开本机的系统管理工具。
func (c *Client) OpenTool(tool string) error {
	var target string
	switch tool {
	case "hyperv-manager":
		target = "virtmgmt.msc"
	case "switch-manager":
		target = "virtmgmt.msc"
	case "hyperv-settings":
		target = "virtmgmt.msc"
	case "services":
		target = "services.msc"
	case "features":
		target = "optionalfeatures"
	case "taskmgr":
		target = "taskmgr"
	default:
		return fmt.Errorf("未知的管理工具: %s", tool)
	}
	return startDetached("cmd", "/c", "start", "", target)
}

// ConnectVM 使用 VMConnect 打开本机虚拟机控制台。
func (c *Client) ConnectVM(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("虚拟机名称不能为空")
	}
	return startDetached("vmconnect.exe", "localhost", name)
}
