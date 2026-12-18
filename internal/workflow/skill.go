package workflow

import (
	"errors"
	"strings"
)

var ErrUnknownSkill = errors.New("没有这个技能")

func SkillInvocation(text string, trigger func(string, string) (string, error)) (invocation, name string, err error) {
	cmd, task, _ := strings.Cut(text, " ")
	// 多行输入不当作触发：技能名后面跟一大段粘贴内容时，更可能是在提问。
	if !strings.HasPrefix(cmd, "/") || len(cmd) < 2 || strings.ContainsAny(text, "\r\n") {
		return "", "", nil
	}
	name = strings.TrimPrefix(cmd, "/")
	out, err := trigger(name, task)
	if errors.Is(err, ErrUnknownSkill) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	return out, name, nil
}
