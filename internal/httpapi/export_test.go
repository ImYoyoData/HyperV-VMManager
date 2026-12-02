package httpapi

import "errors"

// HumanizeErrorForTest 暴露错误可读化函数供外部测试使用。
func HumanizeErrorForTest(err error) string { return humanizeError(err) }

var _ = errors.New
