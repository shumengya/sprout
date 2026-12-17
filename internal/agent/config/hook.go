package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/shumengya/sprout/internal/agent/hook"
)

const HookTemplate = `{
  // 全局 Agent Hook，修改后重启生效。只配置可信命令，默认不执行任何命令。
  // command 直接启动，不经过 shell。相对路径和进程工作目录以本文件所在目录为准。
  // stdin 为一条 JSON，stdout 留空或返回一条 JSON；timeout 单位毫秒，默认 5000。
  "hooks": {
    "BeforeModelRequest": [], // 可返回 {"appendSystem":"本次请求额外说明"}
    "BeforeTool": [
      // matcher 是完整工具名正则；省略或写 "*" 匹配全部。数组按顺序执行。
      // { "command": "pwsh", "args": ["-NoProfile", "-File", "./hooks/check.ps1"],
      //   "matcher": "write|edit", "timeout": 5000 }
    ],
    "AfterTool": [], // 观察真实执行结果（含后台），不能修改
    "TurnFinished": [] // 一轮结束时通知，见 docs/hooks.md
  }
}
`

func HookPath(dataDir string) string { return joinDataDir(dataDir, "hook.jsonc") }

// LoadHooks 只从用户指定的数据目录加载命令，避免进入陌生项目就执行仓库里的脚本。
func LoadHooks(path string) (hook.Set, error) {
	if info, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) || err == nil && info.Size() == 0 {
		if err := os.WriteFile(path, []byte(HookTemplate), 0o600); err != nil {
			return nil, fmt.Errorf("创建 Hook 配置模板失败: %w", err)
		}
	}
	var raw json.RawMessage
	if err := decodeJSONC(path, &raw); err != nil {
		return nil, err
	}
	// 命令配置不允许拼错字段后静默失效，例如 matcher 拼错会变成匹配全部工具。
	var f struct {
		Hooks map[string][]hook.Rule `json:"hooks"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Hooks == nil {
		return nil, fmt.Errorf("%s: 缺少 hooks 对象", path)
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	set, err := hook.Compile(dir, f.Hooks)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return set, nil
}
