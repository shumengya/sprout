import { button, el } from "../../lib/dom";
import { diffRows, grepPreview, outputLines, sanitize, toolStatus, type DiffRow, type Tone } from "../../lib/format";
import type { Entry } from "../../state/transcript";
import { icon } from "../icons";
import { subagent, taskControls } from "./Subagent";
import s from "./Transcript.module.css";

const tones: Record<Tone, string> = { normal: "", ok: s.ok, faint: s.faint, warn: s.warn, error: s.error };
type Tool = Extract<Entry, { kind: "tool" }>;

function diffView(rows: DiffRow[]) {
  const width = String(rows.reduce((max, r) => Math.max(max, r.no), 0)).length;
  const pre = el("pre", s.output);
  for (const r of rows) {
    if (r.op === "gap") pre.append(el("div", s.faint, " ".repeat(width) + " ⋯"));
    else {
      const cls = r.op === "+" ? s.diffAdd : r.op === "-" ? s.diffDel : s.faint;
      pre.append(el("div", "", el("span", s.faint, String(r.no).padStart(width)), " ", el("span", cls, `${r.op} ${r.text}`)));
    }
  }
  return pre;
}

export function toolCard(entry: Tool, preview: boolean, open: boolean, toggle: () => void, controls?: HTMLFormElement) {
  const result = entry.status === "done" ? entry.result : undefined;
  const status = result ? toolStatus(result) : {
    tone: "faint" as const, detail: "", label: entry.status === "running" ? "运行中…" : entry.status === "background" ? "后台运行中…" : "",
  };
  const badge = el("span", s.toolStatus, el("span", tones[status.tone], status.label));
  const head = button(s.toolHeader, toggle,
    el("span", s.toolHead, icon("Chevron", 14), el("span", s.toolName, entry.name),
      el("span", s.toolArgs, open ? entry.command : entry.command.replaceAll("\n", " "))), badge);
  head.title = entry.command;
  head.ariaExpanded = String(open);
  head.disabled = entry.status === "running";
  const root = el("div", s.tool, head);
  if (entry.name === "agent" && entry.status !== "done") {
    const form = controls ?? taskControls(entry.id);
    form.querySelector<HTMLButtonElement>('button[type="button"]')!.hidden = entry.status !== "background";
    root.append(form);
  }
  if (entry.sub) root.append(subagent(entry.sub, open));
  const change = result?.change;
  let remaining = 0, shortened = false;
  if (change) {
    badge.append(el("span", s.diffAdd, `+${change.added}`));
    if (!change.created || change.removed > 0) badge.append(el("span", s.diffDel, `−${change.removed}`));
    const rows = diffRows(change);
    const shown = open ? rows : rows.slice(0, preview ? 16 : 0);
    remaining = rows.length - shown.length;
    if (shown.length) root.append(diffView(shown));
  } else if (result) {
    const lines = outputLines(result);
    let shown = open ? lines : lines.slice(0, preview ? 8 : 0);
    if (!open && entry.name === "grep") shown = shown.map(grepPreview);
    shortened = shown.some((line, i) => line !== lines[i]);
    remaining = lines.length - shown.length;
    if (shown.length) root.append(el("pre", s.output, shown.join("\n")));
  }
  if (open && result?.error && !result.cancelled) {
    root.append(el("pre", `${s.output} ${s.toolError}`, sanitize(result.error)));
  }
  if (remaining || shortened || status.detail) {
    const footer = el("div", s.toolFooter);
    if (remaining || shortened) footer.append(button(s.more, toggle, remaining ? `展开剩余 ${remaining} 行` : "查看原文"));
    if (status.detail) footer.append(el("span", "", status.detail));
    root.append(footer);
  }
  if (change?.truncated && !remaining) root.append(el("div", s.faint, "… 改动较多，后面的没有记录"));
  return root;
}
