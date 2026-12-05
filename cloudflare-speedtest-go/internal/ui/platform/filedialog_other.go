//go:build !windows

package platform

import "fmt"

// FileFilter pairs a display label with semicolon-separated patterns.
type FileFilter struct {
	Label   string
	Pattern string
}

// OpenFileDialog is currently implemented natively on Windows; non-Windows targets return an explicit message.
func OpenFileDialog(_ string, _ []FileFilter) (string, error) {
	return "", fmt.Errorf("当前平台暂不支持原生文件打开对话框，请直接粘贴文本")
}

// SaveFileDialog is currently implemented natively on Windows; non-Windows targets return an explicit message.
func SaveFileDialog(_, _, _ string, _ []FileFilter) (string, error) {
	return "", fmt.Errorf("当前平台暂不支持原生文件保存对话框")
}
