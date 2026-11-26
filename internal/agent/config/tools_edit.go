package config

import (
	"fmt"

	"github.com/tailscale/hujson"
)

// SetToolEnabled 供 /tools 面板写回：把 tools.jsonc 里工具 name 的 enable 改成 enable，注释与排版原样保留。
//
// 内置工具没有条目时（升级后新增的内置工具、用户删掉了那条）补一条 { "enable": ... }；
// 外部工具没有条目就没有执行方式，只能报错。写完按 LoadTools 重新校验，不合法就回滚。
func SetToolEnabled(path, name string, enable bool) error {
	return editJSONC(path, "tools.jsonc", nil, func(text []byte, v *hujson.Value) ([]byte, error) {
		tools := v.Find("/tools")
		if tools == nil || !isJSONObject(tools) {
			return nil, fmt.Errorf("tools.jsonc 里没有 tools 对象")
		}
		obj := tools.Find("/" + jsonPointerEscape(name))
		switch {
		case obj == nil && IsBuiltin(name):
			return insertMember(text, tools, name, fmt.Sprintf(`{ "enable": %s }`, boolLiteral(enable))), nil
		case obj == nil:
			return nil, fmt.Errorf("tools.jsonc 里没有工具 %q", name)
		case !isJSONObject(obj):
			return nil, fmt.Errorf("tools.jsonc 的 tools.%s 不是对象", name)
		}
		return setMember(text, obj, "enable", boolLiteral(enable)), nil
	}, func(path string) error {
		_, err := LoadTools(path)
		return err
	})
}
