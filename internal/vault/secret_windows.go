//go:build windows

package vault

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	cryptProtectLocalMachine = 0x4
	cryptProtectUIForbidden  = 0x1

	userPasswordPrefix    = "dpapi:"
	machinePasswordPrefix = "dpapi-machine:"
)

var (
	crypt32                = windows.NewLazySystemDLL("crypt32.dll")
	procCryptProtectData   = crypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = crypt32.NewProc("CryptUnprotectData")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

func newBlob(data []byte) *dataBlob {
	if len(data) == 0 {
		return &dataBlob{}
	}
	return &dataBlob{cbData: uint32(len(data)), pbData: &data[0]}
}

// protectSecret 用本机范围的 DPAPI 主密钥加密。
// 使用本机范围是为了让开机计划任务（SYSTEM）也能解密自动登录密码；
// 文件仍然只保存在本机，离开这台电脑无法解密。
func protectSecret(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	encrypted, err := cryptProtect([]byte(plain), cryptProtectLocalMachine|cryptProtectUIForbidden)
	if err != nil {
		return "", err
	}
	return machinePasswordPrefix + base64.StdEncoding.EncodeToString(encrypted), nil
}

func unprotectSecret(stored string) (string, error) {
	if stored == "" {
		return "", nil
	}

	if strings.HasPrefix(stored, machinePasswordPrefix) {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, machinePasswordPrefix))
		if err != nil {
			return "", fmt.Errorf("凭据格式损坏: %w", err)
		}
		return cryptUnprotect(raw, cryptProtectLocalMachine|cryptProtectUIForbidden)
	}

	encoded := strings.TrimPrefix(stored, userPasswordPrefix)
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("凭据格式损坏: %w", err)
	}
	// 旧版本用当前用户范围加密。用户自己运行时优先按用户范围解密；
	// 失败时再尝试本机范围，兼容以后手动迁移过的文件。
	if plain, userErr := cryptUnprotect(raw, cryptProtectUIForbidden); userErr == nil {
		return plain, nil
	}
	return cryptUnprotect(raw, cryptProtectLocalMachine|cryptProtectUIForbidden)
}

func cryptProtect(plain []byte, flags uint32) ([]byte, error) {
	in := newBlob(plain)
	var out dataBlob
	ret, _, err := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(in)),
		0,
		0,
		0,
		0,
		uintptr(flags),
		uintptr(unsafe.Pointer(&out)),
	)
	if ret == 0 {
		if err == nil || errors.Is(err, windows.ERROR_SUCCESS) {
			err = errors.New("CryptProtectData 返回失败")
		}
		return nil, fmt.Errorf("加密虚拟机密码失败: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.pbData)))
	return append([]byte(nil), unsafe.Slice(out.pbData, out.cbData)...), nil
}

func cryptUnprotect(encrypted []byte, flags uint32) (string, error) {
	in := newBlob(encrypted)
	var out dataBlob
	ret, _, callErr := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(in)),
		0,
		0,
		0,
		0,
		uintptr(flags),
		uintptr(unsafe.Pointer(&out)),
	)
	if ret == 0 {
		if callErr == nil || errors.Is(callErr, windows.ERROR_SUCCESS) {
			callErr = errors.New("CryptUnprotectData 返回失败")
		}
		return "", fmt.Errorf("解密虚拟机密码失败: %w", callErr)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.pbData)))
	return string(unsafe.Slice(out.pbData, out.cbData)), nil
}
