package platform

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// WorkspaceRoots 只枚举盘符，不探测每个磁盘，避免空光驱和离线映射盘拖慢弹窗。
func WorkspaceRoots() ([]string, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	var roots []string
	for letter := 'A'; letter <= 'Z'; letter++ {
		if mask&1 != 0 {
			roots = append(roots, string(letter)+":"+string(filepath.Separator))
		}
		mask >>= 1
	}
	return roots, nil
}
