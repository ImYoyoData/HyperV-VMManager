//go:build !windows

package vault

import (
	"encoding/base64"
	"strings"
)

// 非 Windows 平台没有 DPAPI，仅用于开发/测试环境。
// 这里用 base64 做最小限度的可逆编码，不要在生产环境依赖它。
func protectSecret(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	return "b64:" + base64.StdEncoding.EncodeToString([]byte(plain)), nil
}

func unprotectSecret(stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	encoded := strings.TrimPrefix(stored, "b64:")
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
