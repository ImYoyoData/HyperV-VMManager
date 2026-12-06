package httpapi

import (
	"errors"
	"strings"
	"testing"
)

// humanizeError 决定用户最终看到什么文案，这里锁定几条容易回归的规则。
func TestHumanizeError(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		want    string // 期望"包含"，空表示只验证不为空且不泄露原文
		notWant string // 不应出现的内容
	}{
		{
			name:  "业务中文提示原样透出",
			input: "这批虚拟机里有 3 个（如 web-001）正在创建中，请等待任务完成，或换一个名称前缀再部署",
			want:  "换一个名称前缀",
		},
		{
			name:  "服务未注册的中文指引原样透出",
			input: "Hyper-V 组件注册不完整，请先重新启用功能，然后重启电脑",
			want:  "注册不完整",
		},
		{
			name:  "PowerShell 命令缺失被翻译",
			input: `无法将"Get-VM"项识别为 cmdlet、函数、脚本文件或可运行程序的名称。`,
			want:  "缺少 Hyper-V 命令",
			// 不应把整段 PowerShell 原文透给用户。
			notWant: "CategoryInfo",
		},
		{
			name:  "权限错误被翻译",
			input: "Access is denied.",
			want:  "没有访问权限",
		},
		{
			name:  "路径不存在被翻译",
			input: `系统找不到指定的路径。`,
			want:  "文件或目录不存在",
		},
		{
			name:    "PowerShell 退出码被翻译",
			input:   "PowerShell 执行失败: exit status 1",
			want:    "",
			notWant: "exit status",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := humanizeError(errors.New(tc.input))
			if got == "" {
				t.Fatal("不应返回空文案")
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Fatalf("期望包含 %q，实际 %q", tc.want, got)
			}
			if tc.notWant != "" && strings.Contains(got, tc.notWant) {
				t.Fatalf("不应包含 %q，实际 %q", tc.notWant, got)
			}
		})
	}
}

// "Hyper-V 组件" 是我们自己提示里常用的中文短语，不能被当成
// "组件未安装"的关键词命中，否则会把具体指引覆盖成笼统文案。
func TestHumanizeErrorKeepsSpecificChineseHint(t *testing.T) {
	raw := "Hyper-V 组件已启用，但系统里没有注册 vmms 服务。请重新启用功能后重启电脑。"
	got := humanizeError(errors.New(raw))
	if got != raw {
		t.Fatalf("具体中文指引不应被改写\n期望: %s\n实际: %s", raw, got)
	}
}
