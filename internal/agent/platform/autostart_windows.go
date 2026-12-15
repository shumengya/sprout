package platform

import (
	"errors"
	"fmt"
	"os"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type runKey interface {
	GetStringValue(string) (string, uint32, error)
	SetStringValue(string, string) error
	DeleteValue(string) error
}

func ServeAutostart(dir, action string) (string, error) {
	const path = `Software\Microsoft\Windows\CurrentVersion\Run`
	var key registry.Key
	var err error
	var exe string
	if action == "on" || action == "toggle" {
		exe, err = os.Executable()
		if err != nil {
			return "", err
		}
		key, _, err = registry.CreateKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.SET_VALUE)
	} else {
		access := uint32(registry.QUERY_VALUE)
		if action == "off" {
			access = registry.SET_VALUE
		}
		key, err = registry.OpenKey(registry.CURRENT_USER, path, access)
		if errors.Is(err, registry.ErrNotExist) {
			return "登录自启未注册", nil
		}
	}
	if err != nil {
		return "", fmt.Errorf("无法打开当前用户的登录启动项：%w", err)
	}
	defer key.Close()
	return serveRunKey(key, exe, dir, action)
}

func serveRunKey(key runKey, exe, dir, action string) (string, error) {
	// 用数据目录区分启动项，同一目录更新程序位置时只替换自己的条目。
	name := "Sprout Serve - " + dir
	if action == "toggle" {
		_, _, err := key.GetStringValue(name)
		switch {
		case errors.Is(err, registry.ErrNotExist):
			action = "on"
		case err != nil:
			return "", fmt.Errorf("查询登录自启失败：%w", err)
		default:
			action = "off"
		}
	}
	switch action {
	case "on":
		target, err := installTarget(exe)
		if err != nil {
			return "", err
		}
		line := windows.ComposeCommandLine([]string{target, "serve", "start", "--data-dir", dir})
		if len(utf16.Encode([]rune(line))) > 260 {
			return "", errors.New("Windows 登录启动命令超过 260 个字符，请缩短程序或数据目录路径")
		}
		if err := key.SetStringValue(name, line); err != nil {
			return "", fmt.Errorf("注册登录自启失败：%w", err)
		}
		return "已开启登录自启，下次登录 Windows 时生效。立即启动请用 /serve start。", nil
	case "off":
		if err := key.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return "", fmt.Errorf("关闭登录自启失败：%w", err)
		}
		return "已关闭登录自启，不影响当前服务。立即停止请用 /serve stop。", nil
	default:
		line, _, err := key.GetStringValue(name)
		if errors.Is(err, registry.ErrNotExist) {
			return "登录自启未注册", nil
		}
		if err != nil {
			return "", err
		}
		return "登录自启已注册：" + line, nil
	}
}
