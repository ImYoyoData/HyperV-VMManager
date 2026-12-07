//go:build !windows

package service

import "errors"

// applyBootStart 仅在 Windows 上可用。
func (s *HyperVService) applyBootStart(enabled bool) error {
	return errors.New("开机启动计划任务仅支持 Windows")
}

func (s *HyperVService) applyBootStartIfNeeded() error { return nil }
