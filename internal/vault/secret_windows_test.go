//go:build windows

package vault

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestSecretRoundTripUsesMachineScope(t *testing.T) {
	encrypted, err := protectSecret("p@ssw0rd-测试")
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	if !strings.HasPrefix(encrypted, machinePasswordPrefix) {
		t.Fatalf("新密码应使用本机范围加密，实际前缀: %s", encrypted)
	}
	plain, err := unprotectSecret(encrypted)
	if err != nil {
		t.Fatalf("解密失败: %v", err)
	}
	if plain != "p@ssw0rd-测试" {
		t.Fatalf("解密结果 = %q", plain)
	}
}

func TestUnprotectLegacyUserScope(t *testing.T) {
	// 模拟旧版本用“当前用户”范围保存的密码。
	raw, err := cryptProtect([]byte("legacy-password"), cryptProtectUIForbidden)
	if err != nil {
		t.Fatalf("加密旧格式失败: %v", err)
	}
	legacy := userPasswordPrefix + base64.StdEncoding.EncodeToString(raw)
	plain, err := unprotectSecret(legacy)
	if err != nil {
		t.Fatalf("解密旧格式失败: %v", err)
	}
	if plain != "legacy-password" {
		t.Fatalf("旧格式解密结果 = %q", plain)
	}
}
