// 页面里的斜杠命令。名字和 TUI 一致；不认识的 /xxx 当普通提问发送（/etc/hosts 这类输入照样能发出去）。

export interface SlashCommand {
  name: string;
  hint: string;
  desc: string;
}

export const slashCommands: SlashCommand[] = [
  { name: "new", hint: "", desc: "开始新会话，旧会话仍可在侧栏找回" },
  { name: "compact", hint: "[-k] [说明]", desc: "把前面的对话总结成摘要；-k 保留最近一轮原文，说明告诉模型摘要要保留什么" },
  { name: "model", hint: "", desc: "切换模型" },
  { name: "effort", hint: "", desc: "调整思考程度" },
  { name: "tree", hint: "", desc: "会话树：切换分支，或回去改问某一轮" },
  { name: "sessions", hint: "", desc: "会话列表" },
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
export function slashMatches(text: string): SlashCommand[] {
  const m = /^\/(\S*)$/.exec(text);
  if (!m) return [];
  const q = m[1].toLowerCase();
  return slashCommands.filter((c) => c.name.startsWith(q));
}
