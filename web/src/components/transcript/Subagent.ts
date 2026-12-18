import { rpc } from "../../api/rpc";
import { button, el } from "../../lib/dom";
import { fmtTokens } from "../../lib/format";
import type { SubRun } from "../../state/transcript";
import s from "./Transcript.module.css";

export function taskControls(id: string) {
  const input = el("input");
  input.ariaLabel = "补充子代理任务";
  input.placeholder = "给这个子代理补充任务";
  const send = el("button", "", "发送");
  const cancel = button("", () => submit(true), "取消此任务");
  const notice = el("span", s.faint);
  notice.role = "status";
  const form = el("form", s.taskControls, input, send, cancel, notice);
  send.disabled = true;
  input.oninput = () => { send.disabled = !input.value.trim(); };
  form.onsubmit = e => { e.preventDefault(); void submit(false); };
  async function submit(stop: boolean) {
    input.disabled = send.disabled = cancel.disabled = true;
    try {
      if (stop) await rpc.cancelSubagent(id);
      else {
        await rpc.sendSubagent(id, input.value.trim());
        input.value = "";
      }
      notice.textContent = stop ? "已请求取消" : "补充消息已排队";
    } catch (e) { notice.textContent = (e as Error).message; }
    finally {
      input.disabled = cancel.disabled = false;
      send.disabled = !input.value.trim();
    }
  }
  return form;
}

export function subagent(sub: SubRun, open: boolean) {
  let head = `子代理 ${sub.agent} · ${sub.steps.length} 次工具调用`;
  if (sub.output > 0) head += ` · 输出 ${fmtTokens(sub.output)} token`;
  const root = el("div", s.sub, el("div", s.faint, head));
  const hidden = open ? 0 : Math.max(0, sub.steps.length - 4);
  if (hidden) root.append(el("div", s.faint, `… 前面还有 ${hidden} 次`));
  for (const step of sub.steps.slice(hidden)) {
    const r = step.result;
    const mark = step.running ? el("span", s.warn, "▸") : r?.cancelled ? el("span", s.warn, "-")
      : r && (r.error || r.exitCode !== 0 || r.timedOut) ? el("span", s.error, "✗") : el("span", s.faint, "✓");
    root.append(el("div", s.subStep, mark, ` ${step.name}(${step.command.replace(/\s+/g, " ")})`));
  }
  if (sub.error) root.append(el("div", s.error, `子代理出错：${sub.error.split("\n")[0]}`));
  return root;
}
