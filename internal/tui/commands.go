package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

const welcomeText = `输入问题后按 Enter 发送；PgUp / PgDn 或鼠标滚轮可以翻看历史；/help 查看全部快捷键。`

const helpText = `快捷键
  Enter           发送；生成中加入待发，工具结束后补充给模型或本轮结束后自动发送
  Alt+↑           输入框为空时，取回最后一条待发消息重新编辑
  Esc             有待发消息时，停止当前轮并接着发送
  Ctrl+J          输入框换行
  Ctrl+C          生成中：取消本轮；自动任务等待中：停止任务；空闲：退出（取消和停止也可以按 Esc）
  Ctrl+D          退出

查看历史
  鼠标滚轮 / PgUp PgDn    滚动对话
  Ctrl+↑ Ctrl+↓           逐行滚动
  Ctrl+Home Ctrl+End      跳到最前 / 最后
  ↑ ↓ Home End            输入框为空时同上
  滚到底部后会自动跟随新内容；上滚期间状态行会提示“有新内容”

复制
  在对话区按住鼠标左键拖动选中文字，松开自动复制；拖到对话区上下边缘会自动滚动
  按任意键或点击别处取消选中

命令（/ 列候选，Tab 补全，↑↓ 选择，Enter 执行，Esc 关闭；部分命令可补全参数）
  /agents             列子代理；/agents send 编号 消息 补充任务；/agents cancel 编号 取消后台任务
  /goal 目标          推进并核验，达成、受阻或满 10 轮即停；/goal status 查看，/goal stop 停止
  /plan [任务]        只读调研，讨论并更新 Markdown 计划；status 查看路径，run 确认执行，stop 退出
  /loop 间隔 任务     立即执行，按间隔重复（如 5m）；/loop status 查看，/loop stop 停止
  /serve              查看后台服务；start 启动，stop 停止所有托管服务（含后台 Web），autostart on|off 开关 Windows 登录自启
  /autostart          切换常驻服务的 Windows 登录自启；on 开启，off 关闭，不影响当前运行状态
  /cron               管理定时任务；/cron daily 08:00 搜索 AI 新闻（需 /serve start）
  /model              打开模型选择器，切换后保留对话历史；/model 引用 直接切换
  /effort             调整思考程度（档位来自 models.jsonc）；/effort 档位 直接切换，生成中也能改，下次请求生效
  /context            查看提示词、记忆、工具、消息和压缩线，任意键关闭；/context 256k、/context 1m 设全局上限
                      /context off 取消；k、m 按 1000 计。上限记进 settings.jsonc，只调小压缩窗口和状态栏分母
  /new                开始新会话（清空对话区和上下文，旧会话可用 /resume 找回）
  /tree               打开会话树：所有分支都在同一个会话里，选中某一轮从那里继续（Enter）或改问那一轮（e）
  /compact            把前面的对话总结成摘要，腾出上下文；/compact 说明 可以告诉模型摘要要特别保留什么，压缩中 Esc 取消
                      /compact -k [说明]（或 --keep-last）保留最近一轮原文，只压缩它之前的对话
  /image 路径          附加一张图片到下一条消息；/image 查看待发送的图片，/image clear 清空
                      消息里直接写现有图片文件的路径（png / jpeg / gif / webp）也会自动附上
                      Ctrl+V 或 Alt+V 粘贴剪贴板里的图片（截图、复制的图片或图片文件）
  /title [all]        让模型总结当前会话并起标题；all 给当前目录下还没起名的会话逐个起标题
  /tidy               让模型挑出当前目录下没用的会话（寒暄、试探之类）并归档，/resume 里 Ctrl+O 可以找回
  /resume             打开会话浏览器，可搜索、重命名、删除（按键提示在浏览器里）；/resume 选择器 直接恢复
  /think              展开 / 折叠全部思考过程；点击单条思考过程或工具调用可以单独展开或收起
  /mouse              开关鼠标上报（滚轮、对话区与输入框的拖选复制；关闭后改用终端自带的选中）
  /tools              开关内置与外部工具（写回 tools.jsonc），查看模型、目录、MCP 服务端与技能
  /mcp                打开 MCP 面板，启用 / 停用服务端与单个工具，r 刷新重连
  /plugins            管理轻量插件，空格启停，Enter 查看详情，r 重载
  /memory             查看、编辑、删除和启停全局与项目记忆
  /skills             打开技能面板，启用 / 停用单个技能，r 重新扫描技能目录
  /技能名 任务         直接触发一个技能（输入 / 会列出可触发的技能）；名字不是技能时按普通提问发送
  /install-sprout     把当前程序注册成全局 sprout 命令（新开的终端里生效）
  /uninstall-sprout   卸载全局 sprout 命令（程序文件不动）
  /update             更新到 GitHub 上的最新发布（下载、校验后替换程序，重启生效）
  /help               显示本帮助
  /quit               退出`

type serveDoneMsg struct {
	report string
	err    error
}

// slash 处理本地斜杠命令。只匹配第一个词，且仅限已知命令：
// 其他以 / 开头的输入（比如路径）会原样交给模型。
func (m *Model) slash(text string) (handled bool, cmd tea.Cmd) {
	name, arg, _ := strings.Cut(text, " ")
	switch name {
	case "/model":
		m.follow = true
		return true, m.modelCmd(strings.TrimSpace(arg))
	case "/resume":
		m.follow = true
		return true, m.resumeCmd(strings.TrimSpace(arg))
	case "/effort":
		m.effortCmd(strings.TrimSpace(arg))
	case "/context":
		m.contextCmd(strings.TrimSpace(arg))
	case "/new":
		m.newSessionCmd()
	case "/agents":
		m.agentsCmd(strings.TrimSpace(arg))
	case "/goal", "/loop":
		m.autoCmd(name, strings.TrimSpace(arg))
	case "/plan":
		m.follow = true
		return true, m.planCmd(strings.TrimSpace(arg))
	case "/serve", "/autostart":
		m.follow = true
		arg = strings.Join(strings.Fields(arg), " ")
		if name == "/autostart" {
			switch arg {
			case "":
				arg = "autostart toggle"
			case "on", "off":
				arg = "autostart " + arg
			default:
				m.add(&entry{kind: kindNotice, text: "用法：/autostart [on|off]，无参切换登录自启"})
				return true, nil
			}
		}
		serve := m.opts.Serve
		if serve == nil {
			m.add(&entry{kind: kindError, text: "当前环境不支持管理常驻服务"})
			return true, nil
		}
		return true, func() tea.Msg {
			report, err := serve(arg)
			return serveDoneMsg{report, err}
		}
	case "/cron":
		m.follow = true
		return true, m.cronCmd(strings.TrimSpace(arg))
	case "/tree":
		m.follow = true
		return true, m.treeCmd()
	case "/compact":
		m.follow = true
		return true, m.compactCmd(strings.TrimSpace(arg))
	case "/title":
		m.follow = true
		return true, m.titleCmd(strings.TrimSpace(arg))
	case "/tidy":
		m.follow = true
		return true, m.tidyCmd(strings.TrimSpace(arg))
	case "/image":
		return true, m.imageCmd(strings.TrimSpace(arg))
	case "/install-sprout", "/uninstall-sprout":
		m.follow = true
		return true, m.installCmd(name == "/uninstall-sprout")
	case "/update":
		m.follow = true
		return true, m.updateCmd()
	case "/help":
		m.add(&entry{kind: kindNotice, text: helpText})
	case "/tools":
		m.toolsCmd()
	case "/mcp":
		m.mcpCmd()
	case "/plugins":
		m.pluginsCmd()
	case "/memory":
		m.memoryCmd()
	case "/skills":
		m.skillsCmd()
	case "/think":
		m.showThink = !m.showThink
		for _, e := range m.entries {
			if e.kind == kindThink && e.open != m.showThink {
				e.open = m.showThink
				e.touch()
			}
		}
		state := "已折叠全部思考过程，点击单条可以展开。"
		if m.showThink {
			state = "已展开全部思考过程，点击单条可以收起。"
		}
		m.add(&entry{kind: kindNotice, text: state})
	case "/mouse":
		m.mouse = !m.mouse
		m.clearSel()
		msg := "鼠标滚轮已关闭，现在可以直接用鼠标选中文字复制；翻页请用 PgUp / PgDn。"
		if m.mouse {
			msg = "鼠标滚轮已开启，可滚动对话；在对话区拖动可选中并复制。\n终端自带的选中需要按住 Shift 再拖动（取决于终端）。"
		}
		m.add(&entry{kind: kindNotice, text: msg})
	case "/quit", "/exit":
		return true, tea.Quit
	default:
		return false, nil
	}
	m.follow = true
	return true, nil
}

// toolsReport 是 /tools 写进对话区的概况。withTools 为 false 时省掉工具一节：工具面板里已经列出来了。
func (m *Model) toolsReport(withTools bool) string {
	info := m.opts.Info
	var b strings.Builder
	fmt.Fprintf(&b, "模型: %s（%s）\n工作目录: %s\n数据目录: %s\n", info.Model, info.Provider, info.Cwd, info.DataDir)
	if withTools {
		if len(info.Tools) == 0 {
			b.WriteString("可用终端工具: 无")
		} else {
			b.WriteString("可用终端工具:")
			for _, t := range info.Tools {
				fmt.Fprintf(&b, "\n  %s  %s", t.Name, t.Detail)
			}
		}
		for _, u := range info.Unavailable {
			b.WriteString("\n  " + u)
		}
		b.WriteString("\n\n")
	} else {
		b.WriteString("\n")
	}
	b.WriteString("MCP 服务端: ")
	if len(info.MCP) == 0 {
		b.WriteString("无（在数据目录的 mcp.jsonc 里配置）")
	}
	for _, s := range info.MCP {
		target := s.URL
		if target == "" {
			target = s.Command
		}
		switch {
		case !s.Enabled:
			fmt.Fprintf(&b, "\n  %s  已停用  %s", s.Name, target)
		case s.Pending:
			fmt.Fprintf(&b, "\n  %s  连接中…  %s", s.Name, target)
		case s.Err != "":
			fmt.Fprintf(&b, "\n  %s  连接失败：%s", s.Name, s.Err)
		default:
			fmt.Fprintf(&b, "\n  %s  %d 个工具  %s", s.Name, s.ToolCount(), target)
			if s.Version != "" {
				fmt.Fprintf(&b, "  （协议 %s）", s.Version)
			}
		}
	}

	b.WriteString("\n\n技能: ")
	if len(info.Skills) == 0 {
		b.WriteString("无（放进数据目录的 skills/ 或项目里的 .agents/skills/）")
	} else {
		names := make([]string, len(info.Skills))
		for i, sk := range info.Skills {
			names[i] = sk.Name
			if !sk.Enabled {
				names[i] += "（已停用）"
			}
		}
		b.WriteString(strings.Join(names, "、"))
	}
	return b.String()
}
