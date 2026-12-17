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
	"github.com/shumengya/sprout/internal/agent/platform"
)

const HooksTemplate = `{
  // 全局 Agent Hooks。仅运行可信命令，修改后重启。示例及返回协议见 docs/hooks.md。
  // 分组 timeout 单位为秒。command 是 shell 命令；带 args 数组时直接启动程序。
  "hooks": {
    "SessionStart": [],
    "UserPromptSubmit": [],
    "PreToolUse": [
      // {
      //   "matcher": "^(Write|Edit)$",
      //   "hooks": [
      //     { "type": "command", "command": "pwsh", "args": ["-NoProfile", "-File", "./hooks/check.ps1"], "timeout": 10 }
      //   ]
      // }
    ],
    "PostToolUse": [],
    "PostToolUseFailure": [],
    "PreModelRequest": [],
    "PostModelRequest": [],
    "PreCompact": [],
    "PostCompact": [],
    "SubagentStart": [],
    "SubagentStop": [],
    "Stop": [],
    "Interrupt": [],
    "SessionEnd": [],
    // Sprout 扩展：逻辑请求前追加系统上下文、整轮结束后通知。
    "BeforeModelRequest": [],
    "TurnFinished": []
  }
}
`

func HooksPath(dataDir string) string { return joinDataDir(dataDir, "hooks.jsonc") }

// LoadHooks 只从用户指定的数据目录加载命令，避免进入陌生项目就执行仓库里的脚本。
func LoadHooks(path string, shells platform.Shells) (hook.Set, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) || err == nil && info.Size() == 0 {
		// 旧文件只作回退，不改写、不合并，避免一条命令执行两遍。
		old := filepath.Join(filepath.Dir(path), "hook.jsonc")
		previous, oldErr := os.Stat(old)
		if oldErr == nil && previous.Size() > 0 {
			path, info, err = old, previous, nil
		} else if oldErr != nil && !errors.Is(oldErr, fs.ErrNotExist) {
			return nil, oldErr
		}
	}
	if errors.Is(err, fs.ErrNotExist) || err == nil && info.Size() == 0 {
		if err := os.WriteFile(path, []byte(HooksTemplate), 0o600); err != nil {
			return nil, fmt.Errorf("创建 Hook 配置模板失败: %w", err)
		}
	}
	var raw json.RawMessage
	if err := decodeJSONC(path, &raw); err != nil {
		return nil, err
	}
	// 命令配置不允许拼错字段后静默失效，例如 matcher 拼错会变成匹配全部工具。
	var f struct {
		Schema string                 `json:"$schema"`
		Hooks  map[string][]hook.Rule `json:"hooks"`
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
	set, err := hook.Compile(dir, f.Hooks, shells)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return set, nil
}
