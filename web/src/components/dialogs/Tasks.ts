import { rpc } from "../../api/rpc";
import { button, el } from "../../lib/dom";
import type { CronMethod, CronRequest, CronResult, WorkflowKind } from "../../protocol/types";
import s from "./Tasks.module.css";

export function taskDialogs(host: HTMLElement, notify: (text: string) => void) {
  let active: HTMLDialogElement | undefined;
  function close() { active?.close(); active?.remove(); active = undefined; }
  function open(title: string) {
    close();
    const heading = el("h2", "", title);
    const status = el("div", s.error);
    status.role = "alert";
    const body = el("div", s.body);
    const footer = el("div", s.row);
    const dialog = el("dialog", s.dialog, heading, body, status, footer);
    dialog.ariaLabel = title;
    dialog.onclose = () => { dialog.remove(); if (active === dialog) active = undefined; };
    active = dialog;
    host.append(dialog);
    async function run(action: () => Promise<void>) {
      status.textContent = "";
      body.inert = footer.inert = true;
      try { await action(); }
      catch (e) { status.textContent = (e as Error).message; }
      finally { body.inert = footer.inert = false; }
    }
    return { dialog, body, footer, run };
  }

  async function review() {
    const { id, path, text } = await rpc.readPlan();
    const { dialog, body, footer, run } = open("确认计划");
    body.append(el("small", "", path), el("pre", "", text));
    const back = button("", close, "继续讨论");
    back.autofocus = true;
    footer.append(el("small", "", "执行后恢复普通工具权限"), back,
      button(s.primary, () => run(async () => {
        await rpc.executePlan(id, text);
        if (active === dialog) close();
      }), "确认执行"));
    dialog.showModal();
  }

  async function workflow(kind: WorkflowKind, args: string) {
    if (args === "stop") {
      await rpc.stopWorkflow(kind);
      notify(kind === "plan" ? "已退出计划模式，文档保留" : `/${kind} 已停止`);
    } else if (kind === "plan" && args === "run") await review();
    else if (!args || args === "status") {
      const { workflow: current } = await rpc.workflow();
      if (!args && kind === "plan") {
        if (current?.kind === "plan") await review();
        else await rpc.startWorkflow(kind, "");
      } else if (current?.kind === kind) notify(`${current.label} · ${current.task || current.path}`);
      else notify(`当前没有 /${kind} 任务。用法：/${kind} ${kind === "loop" ? "5m " : ""}任务`);
    } else await rpc.startWorkflow(kind, args);
  }

  async function cron(args: string) {
    const command = args ? await rpc.parseCron(args) : { method: "cron/list" as const, params: {} };
    const { dialog, body, footer, run } = open("定时任务");
    const schedule = el("input"), prompt = el("textarea"), list = el("div"), logs = el("div");
    schedule.ariaLabel = "执行时间";
    schedule.value = "daily 08:00";
    prompt.ariaLabel = "任务内容";
    prompt.placeholder = "输入要在当前工作目录执行的任务";
    prompt.rows = 2;
    const create = button(s.primary, () => run(async () => {
      await load("cron/create", { schedule: schedule.value.trim(), prompt: prompt.value.trim() });
      prompt.value = "";
    }), "创建任务");
    body.append(el("small", "", "执行时间 · 支持 daily、weekly、monthly、once 和五段 Cron 表达式"),
      el("div", s.row, schedule, create), prompt, logs, list);
    footer.append(button("", () => run(() => load("cron/list")), "刷新列表"), button("", close, "关闭"));
    function jobRow(job: CronResult["jobs"][number]) {
      const { id, running, enable, next } = job;
      const state = next ? `下次 ${new Date(next).toLocaleString()}` : "已暂停";
      const controls = el("div", s.row);
      function action(method: CronMethod, label: string) {
        const btn = button(method === "cron/delete" ? s.danger : "", () => run(() => load(method, { id })), label);
        btn.disabled = running && (method === "cron/run" || method === "cron/delete");
        return btn;
      }
      controls.append(action(enable ? "cron/pause" : "cron/resume", enable ? "暂停" : "恢复"),
        action("cron/run", "立即运行"), action("cron/logs", "日志"), action("cron/delete", "删除"));
      return el("article", s.job, el("small", "", `#${id} · ${job.schedule} ${job.timezone || ""} · ${running ? "运行中 · " : ""}${state}`),
        el("div", "", job.prompt), el("small", "", job.cwd), controls);
    }
    async function load(method: CronMethod, params: CronRequest = {}) {
      if (method === "cron/delete" && !window.confirm(`删除任务 #${params.id}？已生成的会话和日志会保留。`)) {
        if (list.childNodes.length) return;
        method = "cron/list";
        params = {};
      }
      const result = await rpc.cron(method, params);
      list.replaceChildren(...result.jobs.map(jobRow));
      if (!result.jobs.length) list.append(el("p", s.empty, "暂无定时任务"));
      logs.replaceChildren();
      if (method === "cron/logs") {
        logs.append(el("h3", "", `任务 #${params.id} · 执行日志`));
        for (const log of result.logs ?? []) logs.append(el("p", log.error ? s.error : "",
          `${new Date(log.started).toLocaleString()} · ${log.error || log.session || "已完成"}`));
        if (!result.logs?.length) logs.append("暂无记录");
      }
    }
    dialog.showModal();
    body.inert = footer.inert = true;
    try { await load(command.method, command.params); }
    catch (e) { if (active === dialog) close(); throw e; }
    finally { body.inert = footer.inert = false; }
  }
  return { workflow, cron, close };
}
