// 与 TUI 相同的说法和数字格式（internal/tui 的 fmtTokens、fmtSeconds、commandOf 等），两种界面之间切换不用重新认字。

import type { FileChange, ToolResult, WireEvent } from "../protocol/types";

// fmtTokens 把 token 数缩写成 950、2.9k、12k、1.5M。
export function fmtTokens(n: number): string {
  if (n < 0) return "-" + fmtTokens(-n);
  if (n < 1000) return String(n);
  if (n < 1_000_000) return scaled(n, 1000, "k", "M");
  return scaled(n, 1_000_000, "M", "");
}

function scaled(n: number, unit: number, suffix: string, next: string): string {
  const tenths = Math.floor((n * 10 + unit / 2) / unit);
  if (tenths < 100) {
    return tenths % 10 === 0 ? `${tenths / 10}${suffix}` : `${Math.floor(tenths / 10)}.${tenths % 10}${suffix}`;
  }
  const whole = Math.floor((n + unit / 2) / unit);
  if (whole >= 1000 && next !== "") return fmtTokens(whole * unit);
  return `${whole}${suffix}`;
}

// fmtElapsed 写成 12s、1m05s、1h02m03s。
export function fmtElapsed(ms: number): string {
  const s = Math.max(Math.floor(ms / 1000), 0);
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m${String(s % 60).padStart(2, "0")}s`;
  return `${Math.floor(s / 3600)}h${String(Math.floor((s % 3600) / 60)).padStart(2, "0")}m${String(s % 60).padStart(2, "0")}s`;
}

// fmtSeconds 不到 10 秒保留一位小数，再长按 fmtElapsed。
export function fmtSeconds(ms: number): string {
  if (ms < 0) ms = 0;
  return ms < 10_000 ? `${(ms / 1000).toFixed(1)}s` : fmtElapsed(ms);
}

// fmtDur 是工具卡片上的耗时：不到一秒写毫秒。
export function fmtDur(ms: number): string {
  return ms < 1000 ? `${ms}ms` : `${(ms / 1000).toFixed(1)}s`;
}

export function fmtBytes(n: number): string {
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MB`;
  if (n >= 1 << 10) return `${Math.round(n / (1 << 10))} KB`;
  return `${n} B`;
}

// 搜索词放在可能很长的路径之前，与 TUI 的 commandOf 一致。
export function commandOf(name: string, args: string): string {
  try {
    const a = JSON.parse(args) as Record<string, unknown>;
    const str = (k: string) => (typeof a[k] === "string" ? (a[k] as string).trim() : "");
    if (name === "grep" || name === "glob") {
      if (typeof a.pattern !== "string" || !a.pattern) return args;
      const parts = [`「${a.pattern}」`];
      if (name === "grep") {
        if (a.literal) parts.push("字面匹配");
        if (a.ignore_case) parts.push("忽略大小写");
        if (a.glob) parts.push(`glob=${a.glob}`);
      }
      if (typeof a.path === "string" && a.path) parts.push(a.path);
      return parts.join(" · ");
    }
    if (str("command")) {
      const input = typeof a.stdin === "string" ? a.stdin : "";
      return input ? `${str("command")}\n--- stdin ---\n${input}` : str("command");
    }
    if (str("path")) return str("path");
    if (str("description")) return str("agent") ? `${str("agent")}: ${str("description")}` : str("description");
  } catch {
    // 不是 JSON 就原样显示
  }
  return args;
}

// sanitize 去掉命令输出里的 ANSI 转义序列（颜色、反显等）和其他控制字符，制表符换成四个空格，与 TUI 一致。
// 浏览器不解释这些序列，原样显示会变成一串方框和 [7m。
export function sanitize(s: string): string {
  return s
    .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, "") // CSI：颜色、光标移动
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, "") // OSC：窗口标题、超链接
    .replace(/\x1b[@-Z\\-_]/g, "") // 其余两字符序列
    .replace(/\t/g, "    ")
    .replace(/[\x00-\x08\x0b-\x1f\x7f-\x9f]/g, "");
}

// outputLines 合并 stdout 与 stderr，作为预览与行数统计的来源。
export function outputLines(r: ToolResult): string[] {
  let text = sanitize(r.stdout ?? "");
  if (r.stderr) {
    if (text && !text.endsWith("\n")) text += "\n";
    text += sanitize(r.stderr);
  }
  text = text.replace(/\n+$/, "");
  return text === "" ? [] : text.split("\n");
}

// 仅缩短路径前缀，保留正文中的路径和行号。
export function grepPreview(line: string): string {
  return line.replace(/^(?:[A-Za-z]:)?[^:]*[\\/]([^:\\/]+:[0-9]+:)/, "$1");
}

export type Tone = "faint" | "warn" | "error" | "ok" | "normal";

// changeCounts 是 +N -M；新建文件没有删除，只写 +N。与 TUI 一致。
export function changeCounts(c: FileChange): string {
  return !c.created || c.removed > 0 ? `+${c.added} -${c.removed}` : `+${c.added}`;
}

export interface DiffRow {
  no: number; // 删除行是原文行号，其余是新文件的
  op: "+" | "-" | " " | "gap"; // gap 是两段改动之间的分隔
  text: string;
}

// diffRows 把改动片段展开成带行号的行，片段之间插一个 gap。与 TUI 的 diffRows 一致。
export function diffRows(c: FileChange): DiffRow[] {
  const rows: DiffRow[] = [];
  c.hunks.forEach((h, i) => {
    if (i > 0) rows.push({ no: 0, op: "gap", text: "" });
    let oldNo = h.oldStart;
    let newNo = h.newStart;
    for (const l of h.lines) {
      if (l === "") continue;
      const op = l[0];
      const text = sanitize(l.slice(1));
      if (op === "+") rows.push({ no: newNo++, op: "+", text });
      else if (op === "-") rows.push({ no: oldNo++, op: "-", text });
      else {
        rows.push({ no: newNo, op: " ", text });
        oldNo++;
        newNo++;
      }
    }
  });
  return rows;
}

export interface ToolStatusText {
  label: string; // 成功 / 失败（退出码 N）/ 已取消 …，按 tone 着色
  detail: string; // 行数、耗时、这次结果占的上下文，淡色
  tone: Tone;
  text: string; // label 与 detail 拼成的一行
}

// toolStatus 是工具卡片下面那一行：先说成功还是失败，再给行数、耗时和结果占进上下文的 token 估算。
// 退出码只在失败时才写出来，与 TUI 一致。
export function toolStatus(r: ToolResult): ToolStatusText {
  const tokens = r.tokensEst > 0 ? ` · 约 ${fmtTokens(r.tokensEst)} token` : "";
  const make = (label: string, detail: string, tone: Tone): ToolStatusText => ({
    label,
    detail,
    tone,
    text: detail ? `${label} · ${detail}` : label,
  });
  if (r.cancelled) return make("已取消", "", "warn");
  if (r.error) return { label: "失败", detail: "", tone: "error", text: "失败：" + sanitize(r.error).split("\n")[0] };
  if (r.timedOut) return make("超时被终止", "耗时 " + fmtDur(r.durationMs) + tokens, "warn");
  if (r.change) {
    // 增删行数由卡片单独着色，所以不放进 detail；text 里仍带上，后台任务的提示用得到。
    const c = r.change;
    const label = c.created ? "已新建" : r.name === "write" ? "已覆盖" : "已修改";
    const detail = fmtDur(r.durationMs) + tokens;
    return { label, detail, tone: "ok", text: `${label} ${changeCounts(c)} · ${detail}` };
  }
  const n = outputLines(r).length;
  let detail = (n > 0 ? `${n} 行` : "无输出") + " · " + fmtDur(r.durationMs) + tokens;
  if (r.truncated) detail += " · 输出已截断";
  return r.exitCode !== 0 ? make(`失败（退出码 ${r.exitCode}）`, detail, "error") : make("成功", detail, "ok");
}

type Compacted = Extract<WireEvent, { kind: "compacted" }>;

// describeCompacted 把压缩事件写成一句提示。压缩从不静默发生，用户总能看到历史被动过。
export function describeCompacted(e: Compacted): string {
  if (e.manual && e.error) return `压缩上下文失败，对话保持原样：${e.error}`;
  if (e.manual) {
    return `已把前面 ${e.dropped} 条消息总结成摘要（约 ${fmtTokens(e.tokensBefore)} → ${fmtTokens(e.tokensAfter)} token）。上面的内容仍可翻看，之后的回答基于这份摘要。`;
  }
  if (e.error) return `上下文接近上限（约 ${fmtTokens(e.tokensBefore)} token），但生成摘要失败，历史保持原样继续：${e.error}`;
  if (e.mode === "prune") {
    return `上下文接近上限，已裁剪 ${e.dropped} 条较早的工具输出（约 ${fmtTokens(e.tokensBefore)} → ${fmtTokens(e.tokensAfter)} token）`;
  }
  return `上下文接近上限，已把更早的 ${e.dropped} 条消息总结成摘要（约 ${fmtTokens(e.tokensBefore)} → ${fmtTokens(e.tokensAfter)} token）`;
}

// interruptNote 从写进历史的中断消息里取出方括号那句说明。
export function interruptNote(content: string): string {
  const i = content.lastIndexOf("\n\n[对话中断：");
  if (i >= 0) return content.slice(i + 2);
  return content.startsWith("[对话中断：") ? content : "";
}
