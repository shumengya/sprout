package agent

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func callsMsg(calls ...ToolCall) Message { return Message{Role: RoleAssistant, ToolCalls: calls} }

func TestFileActivity(t *testing.T) {
	msgs := []Message{
		callsMsg(call("1", "read", `{"path":"a.go"}`), call("2", "read", `{"path":"b.go","offset":10}`)),
		{Role: RoleTool, ToolID: "1"},
		callsMsg(call("3", "edit", `{"path":"a.go","old_string":"x","new_string":"y"}`)),
		callsMsg(call("4", "write", `{"path":"c.go","content":""}`), call("5", "delete", `{"path":"d.go","dry_run":true}`)),
		callsMsg(call("6", "delete", `{"path":"e.go"}`), call("7", "bash", `{"command":"cat f.go","path":"f.go"}`)),
		callsMsg(call("8", "read", `坏参数`), call("9", "read", `{"path":"b.go"}`)),
	}
	read, changed := fileActivity(msgs)
	if !reflect.DeepEqual(read, []string{"b.go"}) {
		t.Errorf("读过的文件 = %v（改过的 a.go 不应重复出现，dry_run 和别的工具不算）", read)
	}
	if !reflect.DeepEqual(changed, []string{"a.go", "c.go", "e.go"}) {
		t.Errorf("改过的文件 = %v", changed)
	}
}

func TestFileListsRoundTripAndCap(t *testing.T) {
	var many []string
	for i := 0; i < maxListedFiles+5; i++ {
		many = append(many, fmt.Sprintf("f%d.go", i))
	}
	read, changed := finishLists(many, []string{"x.go"})
	if len(read) != maxListedFiles || read[0] != "f5.go" {
		t.Fatalf("超出上限时保留最近的 %d 个: %d 个，首个 %s", maxListedFiles, len(read), read[0])
	}
	layer := "## 用户目标\n做事" + formatFileLists(read, changed)
	text, r, c := splitFileLists(layer)
	if text != "## 用户目标\n做事" || !reflect.DeepEqual(r, read) || !reflect.DeepEqual(c, changed) {
		t.Fatalf("拆不回原样: %q %v %v", text, r, c)
	}
	if formatFileLists(nil, nil) != "" {
		t.Error("没有文件时不附清单")
	}
	if text, r, c := splitFileLists("旧会话的摘要"); text != "旧会话的摘要" || r != nil || c != nil {
		t.Error("没有清单的摘要原样返回")
	}
	if !strings.Contains(layer, "<modified-files>\nx.go\n</modified-files>") {
		t.Errorf("清单格式: %q", layer)
	}
}

func TestMergeFileLists(t *testing.T) {
	read, changed := mergeFileLists([]string{"a", "b"}, []string{"c"}, []string{"a", "d"}, []string{"b"})
	if !reflect.DeepEqual(read, []string{"a", "d"}) || !reflect.DeepEqual(changed, []string{"c", "b"}) {
		t.Fatalf("合并结果 read=%v changed=%v", read, changed)
	}
}

func TestMergedLayerKeepsFileListsDeterministically(t *testing.T) {
	// 合并最旧的两层时，清单不交给模型改写：模型只看到正文，清单按规则合并后接在合并结果后面。
	var mergeInput string
	p := &funcProv{fn: func(req Request) Response {
		if req.System == mergeSummarySystemPrompt {
			mergeInput = req.Messages[0].Text()
			return Response{Message: NewTextMessage(RoleAssistant, "合并后的正文"), StopReason: StopStop}
		}
		if isSummaryReq(req) {
			return Response{Message: NewTextMessage(RoleAssistant, "新的一层"), StopReason: StopStop}
		}
		return Response{Message: NewTextMessage(RoleAssistant, "好"), StopReason: StopStop}
	}}
	a := newAgentCfg(t, Config{Provider: p, Retry: &RetryPolicy{}})
	old := joinSummary([]string{
		"第一层" + formatFileLists([]string{"a.go"}, nil),
		"第二层" + formatFileLists(nil, []string{"b.go"}),
		"第三层",
	})
	a.Restore(textTurns(2, 5), old)
	head := []Message{callsMsg(call("1", "read", `{"path":"c.go"}`))}
	got, err := (&turn{a: a, ctx: t.Context()}).foldSummary(head, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(mergeInput, fileListNote) {
		t.Errorf("合并请求不应带清单: %q", mergeInput)
	}
	layers := splitSummary(got)
	if len(layers) != maxSummaryLayers {
		t.Fatalf("层数 = %d", len(layers))
	}
	if want := "合并后的正文" + formatFileLists([]string{"a.go"}, []string{"b.go"}); layers[0] != want {
		t.Errorf("合并层 = %q，期望 %q", layers[0], want)
	}
	if want := "新的一层" + formatFileLists([]string{"c.go"}, nil); layers[2] != want {
		t.Errorf("新的一层 = %q", layers[2])
	}
}
