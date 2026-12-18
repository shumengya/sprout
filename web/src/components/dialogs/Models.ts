import { rpc } from "../../api/rpc";
import { button, el } from "../../lib/dom";
import { fmtTokens } from "../../lib/format";
import type { Info, EffortList, ModelInfo } from "../../protocol/types";
import { icon } from "../icons";
import s from "./Settings.module.css";

export function modelSettings(section: HTMLElement) {
  const note = (text: string) => el("p", s.note, text);
  const status = el("div"), levels = el("div", s.levels), list = el("div"), search = el("input");
  const provider = el("select", s.provider, new Option("全部供应商", ""));
  provider.ariaLabel = "按供应商筛选";
  search.type = "search";
  search.placeholder = "搜索模型或供应商";
  const collapsed = new Set<string>();
  section.append(note("更改会保存到 settings.jsonc，并同步到当前服务的所有标签页。"), status,
    el("h3", "", "思考程度"), levels, el("h3", "", "切换模型"),
    el("div", s.filters, el("label", s.search, icon("Search"), search), provider), list);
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
    renderList();
  }
  function renderList() {
    list.replaceChildren();
    if (busy) list.append(note("当前轮次结束后才能切换模型。"));
    if (!models) {
      if (!status.textContent) list.append(el("p", "", "读取中…"));
      return;
    }
    const q = search.value.trim().toLowerCase();
    const groups = new Map<string, ModelInfo[]>();
    for (const m of models) {
      if ((provider.value && m.provider !== provider.value) || !m.ref.toLowerCase().includes(q)) continue;
      if (!groups.has(m.provider)) groups.set(m.provider, []);
      groups.get(m.provider)!.push(m);
    }
    if (!groups.size) list.append(note("没有匹配的模型"));
    for (const [name, items] of groups) {
      const group = el("details", s.modelGroup, el("summary", "", icon("Chevron", 15), name, el("span", "", String(items.length))));
      group.open = !!q || !!provider.value || !collapsed.has(name);
      group.ontoggle = () => {
        if (!group.isConnected || q || provider.value) return;
        if (group.open) collapsed.delete(name); else collapsed.add(name);
      };
      for (const m of items) {
        const desc = `${fmtTokens(m.contextWindow)} 上下文${m.vision ? " · 识图" : ""}${m.tools ? "" : " · 无工具"}`;
        const btn = button(s.model, () => change(rpc.switchModel(m.ref)), el("span", "", m.model, el("small", "", desc)));
        btn.title = m.ref;
        btn.disabled = busy || pending;
        btn.ariaPressed = String(m.current);
        if (m.current) btn.append(icon("Check", 18));
        group.append(btn);
      }
      list.append(group);
    }
  }
  search.oninput = provider.onchange = renderList;
  return (next: Info | null, running: boolean) => {
    const reload = !version || info?.model !== next?.model;
    info = next;
    busy = running;
    if (reload) {
      const id = ++version;
      models = effort = undefined;
      const reject = (e: Error) => { if (id === version) { fail(e); render(); } };
      rpc.models().then(r => {
        if (id !== version) return;
        models = r.models;
        const prev = provider.value, names = new Set(models.map(m => m.provider));
        provider.replaceChildren(new Option(`全部供应商 · ${models.length}`, ""), ...Array.from(names, name => new Option(name, name)));
        if (names.has(prev)) provider.value = prev;
        render();
      }, reject);
      rpc.efforts().then(r => { if (id === version) { effort = r; render(); } }, reject);
    }
    render();
  };
}
