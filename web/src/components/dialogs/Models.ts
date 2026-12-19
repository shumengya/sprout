import { rpc } from "../../api/rpc";
import { button, el, iconButton } from "../../lib/dom";
import { fmtTokens } from "../../lib/format";
import type { Info, EffortList, ModelInfo, ModelList } from "../../protocol/types";
import { icon } from "../icons";
import { modelPicker } from "./ModelPicker";
import s from "./Settings.module.css";
import p from "./ModelPicker.module.css";

export function modelSettings(section: HTMLElement) {
  const note = (text: string) => el("p", s.note, text);
  const status = el("div"), levels = el("div", s.levels), list = el("div"), search = el("input");
  const provider = el("select", s.provider, new Option("全部渠道商", ""));
  provider.ariaLabel = "按渠道商筛选";
  search.type = "search";
  search.placeholder = "搜索模型或渠道商";
  const collapsed = new Set<string>();
  const add = button(p.action, () => openPicker(), icon("Plus"), "添加渠道商");
  section.append(note("选择会同步到当前服务的所有标签页。"),
    el("h3", "", "思考程度"), levels, el("div", p.heading, el("h3", "", "切换模型"), add), status,
    el("div", s.filters, el("label", s.search, icon("Search"), search), provider), list);
  let info: Info | null, busy = false, pending = false;
  let catalog: ModelList | undefined, effort: EffortList | undefined;
  let version = 0, savedProvider = "";
  function openPicker(name?: string, discover = false) {
    modelPicker(section, name, discover, (saved, notice) => {
      status.role = "status";
      status.className = s.note;
      status.textContent = notice;
      search.value = "";
      collapsed.delete(saved);
      savedProvider = saved;
      sync(info, busy, true);
    });
  }
  function fail(e: Error) {
    status.role = "alert";
    status.className = s.error;
    status.textContent = e.message;
  }
  async function change(request: Promise<{ notice: string }>) {
    pending = true;
    status.className = s.note;
    status.textContent = "";
    status.role = "status";
    render();
    try {
      status.textContent = (await request).notice;
    } catch (err) { fail(err as Error); }
    finally { pending = false; render(); }
  }
  function deleteButton(index: ModelList, current: ModelInfo | undefined, name: string, model?: ModelInfo) {
    const label = model ? `删除模型 ${model.ref}` : `删除渠道商 ${name}`;
    const remove = iconButton(label, icon("Trash", 16), async () => {
      let message: string;
      if (model) {
        message = `删除模型「${model.ref}」？渠道配置和密钥将保留。`;
      } else {
        const count = index.models.filter(m => m.provider === name).length;
        message = `删除渠道商「${name}」？将移除本地连接配置和保存的密钥。`;
        if (count) message += `该渠道下的全部 ${count} 个模型也会移除。`;
      }
      const affected = (ref: string) => model ? ref === model.ref : ref.startsWith(name + "/");
      const refs = [affected(index.default) && "默认模型", affected(index.fastModel) && "快捷模型"].filter(Boolean);
      const replacement = refs.length ? current?.ref : undefined;
      if (replacement) message += `\n${refs.join("和")}将改为当前模型「${replacement}」。`;
      if (!window.confirm(message)) return;
      const target = model ? { kind: "model" as const, model: model.model } : { kind: "provider" as const };
      await change(rpc.deleteModel({ ...target, name, revision: index.revision, replacement }));
      sync(info, busy, true);
    }, p.remove);
    if (!model) remove.append(el("span", "", "删除渠道商"));
    const inUse = model ? model.current : current?.provider === name;
    remove.disabled = pending || busy || !!inUse;
    if (inUse) remove.title = model ? "请先切换到其他模型" : "请先切换到其他渠道商的模型";
    return remove;
  }
  function render() {
    add.disabled = pending || busy;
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
    if (busy) list.append(note("当前轮次结束后才能切换模型或修改渠道商。"));
    if (!catalog) {
      if (!status.textContent) list.append(el("p", "", "读取中…"));
      return;
    }
    const q = search.value.trim().toLowerCase();
    const groups = new Map<string, ModelInfo[]>();
    const current = catalog.models.find(m => m.current);
    for (const name of catalog.providers) {
      if ((!provider.value || provider.value === name) && name.toLowerCase().includes(q)) groups.set(name, []);
    }
    for (const m of catalog.models) {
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
      if (!items.length) group.append(el("p", p.noModels, "暂无模型。可拉取模型，或在「管理」中手动添加。"));
      for (const m of items) {
        const desc = `${fmtTokens(m.contextWindow)} 上下文${m.vision ? " · 识图" : ""}${m.tools ? "" : " · 无工具"}`;
        const btn = button(s.model, () => change(rpc.switchModel(m.ref)), el("span", "", m.model, el("small", "", desc)));
        btn.title = m.ref;
        btn.disabled = busy || pending;
        btn.ariaPressed = String(m.current);
        if (m.current) btn.append(icon("Check", 18));
        group.append(el("div", p.modelRow, btn, deleteButton(catalog, current, name, m)));
      }
      const edit = button(p.action, () => openPicker(name), "管理");
      const pull = button(p.action, () => openPicker(name, true), icon("Refresh", 14), "拉取模型");
      edit.ariaLabel = `管理 ${name}`;
      pull.ariaLabel = `拉取 ${name} 的模型`;
      edit.disabled = pull.disabled = pending || busy;
      list.append(el("div", p.group, group, el("div", p.actions, edit, pull, deleteButton(catalog, current, name))));
    }
  }
  search.oninput = provider.onchange = renderList;
  function sync(next: Info | null, running: boolean, force = false) {
    const reload = force || !version || info !== next;
    info = next;
    busy = running;
    if (reload) {
      const id = ++version;
      catalog = effort = undefined;
      const reject = (e: Error) => { if (id === version) { fail(e); render(); } };
      rpc.models().then(r => {
        if (id !== version) return;
        catalog = r;
        const prev = savedProvider || provider.value;
        savedProvider = "";
        provider.replaceChildren(new Option(`全部渠道商 · ${r.providers.length}`, ""), ...r.providers.map(name => new Option(name, name)));
        if (r.providers.includes(prev)) provider.value = prev;
        render();
      }, reject);
      rpc.efforts().then(r => { if (id === version) { effort = r; render(); } }, reject);
    }
    render();
  }
  return sync;
}
