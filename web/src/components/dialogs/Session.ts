import { rpc } from "../../api/rpc";
import { button, el } from "../../lib/dom";
import { scopeGroups } from "./ScopeGroups";
import base from "./Settings.module.css";
import s from "./Runtime.module.css";

export function contextSettings(section: HTMLElement) {
  const limit = el("input"), stats = el("div"), note = el("p", base.note);
  limit.ariaLabel = "全局上下文上限";
  limit.placeholder = "例如 256k、1m";
  async function load(value?: string) {
    controls.inert = true;
    note.className = base.note;
    try {
      note.textContent = value ? (await rpc.setContext(value)).notice : "";
      const data = await rpc.context();
      limit.value = data.limit ? String(data.limit) : "";
      stats.replaceChildren(el("h3", "", data.model),
        el("p", base.note, `${data.messages} 条消息 · 当前 ${data.current} / ${data.window} · 压缩线 ${data.budget}`),
        el("h3", "", `估算分布 · ${data.estimated} tokens`));
      for (const part of data.parts.filter(p => p.tokens > 0)) {
        const bar = el("progress");
        bar.max = data.estimated;
        bar.value = part.tokens;
        stats.append(el("div", s.part, part.name, bar, el("code", "", part.tokens.toLocaleString())));
      }
      if (data.tools?.length) stats.append(el("h3", "", `工具定义 · 共 ${data.toolCount} 项`),
        el("div", base.tools, ...data.tools.map(t => el("code", "", `${t.name} · ${t.tokens}`))));
    } catch (e) { note.className = base.error; note.textContent = (e as Error).message; }
    finally { controls.inert = false; }
  }
  const controls = el("div", base.levels, el("label", base.search, limit),
    button("", () => load(limit.value.trim()), "设置上限"), button("", () => load("off"), "取消上限"), button("", () => load(), "刷新"));
  section.append(el("p", base.note, "全局上限仅缩小模型窗口，下次请求生效。"), controls, note, stats);
  void load();
}

export function agentSettings(section: HTMLElement) {
  const list = el("div"), catalog = el("div"), note = el("p", base.note);
  async function load() {
    const { tasks, types } = await rpc.subagents();
    catalog.replaceChildren(...scopeGroups(types.map(({ name, description, scope, source, model }) => {
      const origin = source === "内置" || source === "插件" ? source : "自定义";
      const meta = el("div", s.meta, el("div", s.name, el("code", "", name),
        el("span", s.origin, `${origin} · ${model || "跟随主模型"}`)), el("small", "", description));
      return [scope, el("div", base.row, meta)];
    }), "暂无子代理类型"));
    list.replaceChildren();
    if (!tasks.length) list.append(el("p", base.note, "当前没有运行中的子代理"));
    for (const { id, background, description } of tasks) {
      const input = el("input");
      input.placeholder = "补充任务或消息";
      input.ariaLabel = `补充任务 ${id}`;
      const send = button("", () => run(async () => {
        await rpc.sendSubagent(id, input.value);
        input.value = "";
        note.textContent = "消息已排队";
      }), "发送");
      const controls = el("div", base.levels, el("label", base.search, input), send);
      if (background) controls.append(button(base.error, () => run(async () => {
        await rpc.cancelSubagent(id);
        note.textContent = "已请求取消后台子代理";
        controls.inert = true;
      }), "取消任务"));
      list.append(el("div", s.block, el("h3", "", description), el("p", base.note, `${background ? "后台" : "前台"} · ${id}`), controls));
    }
  }
  async function run(action: () => Promise<void>) {
    list.inert = refresh.disabled = true;
    note.className = base.note;
    note.textContent = "";
    try { await action(); }
    catch (e) { note.className = base.error; note.textContent = (e as Error).message; }
    finally { list.inert = refresh.disabled = false; }
  }
  const refresh = button("", () => run(load), "刷新列表");
  section.append(el("div", s.intro, "运行中的任务", el("div", base.levels, refresh)), note, list, el("hr", s.divider), catalog);
  void run(load);
}
