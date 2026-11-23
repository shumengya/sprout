package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// DefaultWebUIAddr 是 sprout web 默认的监听地址：只给本机用。
const DefaultWebUIAddr = "127.0.0.1:3939"

// WebUITemplate 是首次运行时生成的 webui.jsonc。
const WebUITemplate = `// Sprout WebUI 配置（sprout web；JSONC：支持 // 和 /* */ 注释，以及尾逗号）。
// 命令行参数（--addr、--open）优先于这里。修改后需要重启 sprout web 才会生效。
{
  // 监听地址（host:port）。默认只给本机用。
  // 改成 0.0.0.0:3939 会对局域网开放：拿到启动时打印的令牌的人就能在这台机器上执行任意命令，
  // 而且没有 HTTPS。需要远程用时更建议 ssh -L 3939:127.0.0.1:3939 转发。
  "addr": "127.0.0.1:3939",

  // 启动后自动用默认浏览器打开页面。打不开时只在终端打印地址。
  "openBrowser": true,

  // 额外放行的来源，只在开发前端时需要，例如 Vite 开发服务器 "http://localhost:5173"。
  // 不是 CORS：只是让经 Vite 代理过来的请求通过来源校验，令牌照样要。
  "allowOrigins": [],
}
`

// WebUIFile 是 webui.jsonc 的内容。字段为零值时用默认值，见 WebUIFile 的方法。
type WebUIFile struct {
	Addr         string   `json:"addr"`
	OpenBrowser  *bool    `json:"openBrowser"`
	AllowOrigins []string `json:"allowOrigins"`
}

// ListenAddr 返回监听地址，没写时是 DefaultWebUIAddr。
func (f *WebUIFile) ListenAddr() string {
	if strings.TrimSpace(f.Addr) == "" {
		return DefaultWebUIAddr
	}
	return strings.TrimSpace(f.Addr)
}

// Open 报告启动后是否打开浏览器，没写时为 true。
func (f *WebUIFile) Open() bool { return f.OpenBrowser == nil || *f.OpenBrowser }

// WebUIPath 是 webui.jsonc 的路径。
func WebUIPath(dataDir string) string { return joinDataDir(dataDir, "webui.jsonc") }

// LoadWebUI 读取并校验 webui.jsonc。
func LoadWebUI(path string) (*WebUIFile, error) {
	var f WebUIFile
	if err := decodeJSONC(path, &f); err != nil {
		return nil, err
	}
	if probs := f.problems(); len(probs) > 0 {
		return nil, &ValidationError{Path: path, Problems: probs}
	}
	return &f, nil
}

func (f *WebUIFile) problems() []string {
	var out []string
	if f.Addr != "" {
		if err := CheckListenAddr(f.Addr); err != nil {
			out = append(out, "addr "+err.Error())
		}
	}
	for i, o := range f.AllowOrigins {
		if err := checkOrigin(o); err != nil {
			out = append(out, fmt.Sprintf("allowOrigins[%d] %q %v", i, o, err))
		}
	}
	return out
}

// CheckListenAddr 校验 host:port 形式的监听地址。命令行的 --addr 也用它。
func CheckListenAddr(addr string) error {
	_, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("必须是 host:port，例如 %s：%v", DefaultWebUIAddr, err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("端口必须是 1 到 65535 之间的整数，当前是 %q", port)
	}
	return nil
}

// checkOrigin 校验来源：http(s)://host[:port]，不带路径、查询和片段。
func checkOrigin(o string) error {
	u, err := url.Parse(o)
	switch {
	case err != nil:
		return fmt.Errorf("不是合法的地址：%v", err)
	case u.Scheme != "http" && u.Scheme != "https":
		return errors.New("必须以 http:// 或 https:// 开头")
	case u.Host == "":
		return errors.New("缺少主机名")
	case (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil:
		return errors.New("只能是来源（协议 + 主机 + 端口），不能带路径、查询或用户名")
	}
	return nil
}

// EnsureWebUITemplate 在文件缺失或为空时写入模板，已有内容则原样保留。
func EnsureWebUITemplate(path string) (created bool, err error) {
	if info, statErr := os.Stat(path); statErr == nil && info.Size() > 0 {
		return false, nil
	} else if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return false, fmt.Errorf("检查 WebUI 配置失败: %w", statErr)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return false, fmt.Errorf("创建 WebUI 配置模板失败: %w", err)
	}
	if _, err := f.WriteString(WebUITemplate); err != nil {
		f.Close()
		return false, fmt.Errorf("写入 WebUI 配置模板失败: %w", err)
	}
	return true, f.Close()
}

// webuiTemplateMatches 供测试比较模板与仓库里的示例文件，统一换行后再比。
func webuiTemplateMatches(b []byte) bool {
	return bytes.Equal(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")), []byte(WebUITemplate))
}
