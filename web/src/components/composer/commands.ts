// 页面里的斜杠命令。名字和 TUI 一致；不认识的 /xxx 当普通提问发送（/etc/hosts 这类输入照样能发出去）。

export interface SlashCommand {
  name: string;
  hint: string;
  desc: string;
}

export const slashCommands: SlashCommand[] = [
  { name: "new", hint: "[工作区绝对路径]", desc: "在当前或指定工作区开始新会话" },
  { name: "goal", hint: "目标", desc: "自动推进目标，最多 10 轮；stop 停止" },
  { name: "plan", hint: "[任务]", desc: "只读调研和修订计划；run 查看并确认执行" },
  { name: "loop", hint: "间隔 任务", desc: "在当前会话重复执行，例如 5m 检查构建；stop 停止" },
  { name: "cron", hint: "[时间 任务]", desc: "管理后台定时任务，例如 daily 08:00 整理日报" },
  { name: "compact", hint: "[-k] [说明]", desc: "把前面的对话总结成摘要；-k 保留最近一轮原文，说明告诉模型摘要要保留什么" },
  { name: "model", hint: "", desc: "切换模型" },
  { name: "effort", hint: "", desc: "调整思考程度" },
  { name: "tree", hint: "", desc: "会话树：切换分支，或回去改问某一轮" },
  { name: "resume", hint: "", desc: "打开会话列表" },
  { name: "archive", hint: "", desc: "查看已归档的会话，移回原目录" },
  { name: "title", hint: "[all]", desc: "让模型为当前会话或所有未命名会话生成标题" },
  { name: "tidy", hint: "", desc: "让模型识别并归档当前目录无用的短会话" },
  { name: "sessions", hint: "", desc: "会话列表" },
  { name: "memory", hint: "", desc: "管理全局和项目记忆" },
  { name: "context", hint: "[上限 | off]", desc: "查看上下文占用，设置窗口上限" },
  { name: "agents", hint: "[send | cancel]", desc: "查看子代理、补充任务或取消后台任务" },
  { name: "tools", hint: "", desc: "管理内置和外部工具" },
  { name: "plugins", hint: "", desc: "管理和重载插件" },
  { name: "mcp", hint: "", desc: "管理和重连 MCP 服务" },
  { name: "skills", hint: "", desc: "启停和重新扫描技能" },
  { name: "settings", hint: "", desc: "打开设置" },
  { name: "theme", hint: "", desc: "切换浅色 / 深色" },
];

// parseSlash 认出斜杠命令，返回命令名与参数；不是已知命令时返回 null。
export function parseSlash(text: string): { name: string; args: string } | null {
  const m = /^\/(\S+)(?:\s+([\s\S]*))?$/.exec(text.trim());
  if (!m) return null;
  const name = m[1].toLowerCase();
  if (!slashCommands.some((c) => c.name === name)) return null;
  return { name, args: (m[2] ?? "").trim() };
}

// slashMatches 是输入框里正在输入命令名时的候选。
export function slashMatches(text: string, skills: string[] = []): SlashCommand[] {
  const m = /^\/(\S*)$/.exec(text);
  if (!m) return [];
  const q = m[1].toLowerCase();
  const matches = slashCommands.filter(c => c.name.startsWith(q));
  for (const name of skills) {
    if (name.toLowerCase().startsWith(q) && !slashCommands.some(c => c.name === name.toLowerCase())) {
      matches.push({ name, hint: "[任务]", desc: "使用技能" });
    }
  }
  return matches;
}
