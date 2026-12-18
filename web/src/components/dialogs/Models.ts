import { rpc } from "../../api/rpc";
import { button, el } from "../../lib/dom";
import { fmtTokens } from "../../lib/format";
import type { Info, EffortList, ModelInfo } from "../../protocol/types";
import { icon } from "../icons";
import s from "./Settings.module.css";

export function modelSettings(section: HTMLElement) {
  const note = (text: string) => el("p", s.note, text);
  const status = el("div"), levels = el("div", s.levels), list = el("div"), search = el("input");
  search.placeholder = "搜索模型";
  section.append(note("更改会保存到 settings.jsonc，并同步到当前服务的所有标签页。"), status,
    el("h3", "", "思考程度"), levels, el("h3", "", "切换模型"), el("label", s.search, icon("Search"), search), list);
  let info: Info | null, busy = false, pending = false;
  let models: ModelInfo[] | undefined, effort: EffortList | undefined;
  let version = 0;
  function fail(e: Error) {
    status.role = "alert";
    status.className = s.error;
    status.textContent = e.message;
  }
  async function change(request: Promise<{ notice: string }>) {
    pending = true;
    status.className = "";
    status.textContent = "";
    status.role = "status";
    render();
    try {
      status.textContent = (await request).notice;
    } catch (err) { fail(err as Error); }
    finally { pending = false; render(); }
  }
  function render() {
    levels.replaceChildren();
    if (effort?.unsupported) levels.append(note(effort.unsupported));
    else for (const level of effort?.levels ?? []) {
      const btn = button("", () => change(rpc.setEffort(level.name)), level.name);
      btn.title = level.detail;
      btn.disabled = pending;
      btn.ariaPressed = String(level.name === (info?.effort || effort?.current));
      levels.append(btn);
    }
    list.replaceChildren();
    if (busy) list.append(note("当前轮次结束后才能切换模型。"));
    if (!models) {
      if (!status.textContent) list.append(el("p", "", "读取中…"));
      return;
    }
    const q = search.value.trim().toLowerCase();
    const matches = models.filter(m => m.ref.toLowerCase().includes(q));
    if (!matches.length) list.append(note("没有匹配的模型"));
    for (const m of matches) {
      const desc = `${fmtTokens(m.contextWindow)} 上下文${m.vision ? " · 识图" : ""}${m.tools ? "" : " · 无工具"}`;
      const btn = button(s.model, () => change(rpc.switchModel(m.ref)), el("span", "", m.ref, el("small", "", desc)));
      btn.disabled = busy || pending;
      btn.ariaPressed = String(m.current);
      if (m.current) btn.append(icon("Check", 18));
      list.append(btn);
    }
  }
  search.oninput = render;
  return (next: Info | null, running: boolean) => {
    const reload = !version || info?.model !== next?.model;
    info = next;
    busy = running;
    if (reload) {
      const id = ++version;
      models = effort = undefined;
      const reject = (e: Error) => { if (id === version) { fail(e); render(); } };
      rpc.models().then(r => { if (id === version) { models = r.models; render(); } }, reject);
      rpc.efforts().then(r => { if (id === version) { effort = r; render(); } }, reject);
    }
    render();
  };
}
