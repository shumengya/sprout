import { rpc } from "../../api/rpc";
import { button, el } from "../../lib/dom";
import { fmtTokens } from "../../lib/format";
import type { Info, ModelInfo } from "../../protocol/types";
import { icon } from "../icons";
import s from "./QuickPicker.module.css";

export function quickPicker(root: HTMLElement, model: HTMLButtonElement, effort: HTMLButtonElement,
  manage: () => void, notify: (text: string, error?: boolean) => void) {
  let active: HTMLButtonElement | undefined, listeners: AbortController | undefined;
  let info: Info | null = null, busy = false, switching = false, saving = false;
  const panel = el("div", s.panel);
  panel.tabIndex = -1;
  const list = el("div", s.list);
  list.id = "quick-choices";
  list.role = "listbox";
  for (const trigger of [model, effort]) {
    trigger.ariaHasPopup = "listbox";
    trigger.ariaExpanded = "false";
    trigger.setAttribute("aria-controls", list.id);
  }

  function close() {
    if (!active) return;
    listeners?.abort();
    active.ariaExpanded = "false";
    active = undefined;
    panel.remove();
  }
  function update(next: Info | null, running: boolean, changing: boolean) {
    if (changing || info?.model !== next?.model || info?.effort !== next?.effort || info?.cwd !== next?.cwd ||
      (active === model && busy !== running)) close();
    info = next;
    busy = running;
    switching = changing;
    model.disabled = effort.disabled = switching || saving || !info;
  }
  async function choose(value: string, selected: boolean) {
    const pickModel = active === model;
    close();
    if (selected) return;
    saving = true;
    model.disabled = effort.disabled = true;
    try {
      const result = await (pickModel ? rpc.switchModel(value) : rpc.setEffort(value));
      notify(result.notice);
    } catch (e) { notify((e as Error).message, true); }
    finally { saving = false; update(info, busy, switching); }
  }
  function option(label: string, value: string, selected: boolean) {
    const row = button(s.option, () => choose(value, selected), el("span", "", label));
    row.role = "option";
    row.ariaSelected = String(selected);
    row.disabled = !info?.available || (active === model && busy);
    if (selected) row.append(icon("Check", 16));
    return row;
  }
  function showModels(models: ModelInfo[], query: string) {
    list.replaceChildren();
    const q = query.trim().toLowerCase();
    let group: HTMLElement | undefined;
    for (const m of models) {
      if (!m.ref.toLowerCase().includes(q)) continue;
      if (group?.ariaLabel !== m.provider) {
        group = el("div", s.group, el("div", s.label, m.provider));
        group.role = "group";
        group.ariaLabel = m.provider;
        list.append(group);
      }
      const row = option(m.model, m.ref, m.current);
      row.ariaLabel = row.title = m.ref;
      row.append(el("small", "", fmtTokens(m.contextWindow)));
      group.append(row);
    }
    if (!group) list.append(el("div", s.message, "没有匹配的模型"));
    list.scrollTop = 0;
  }
  function place() {
    const rect = active!.getBoundingClientRect();
    const view = window.visualViewport;
    const top = view?.offsetTop ?? 0, bottom = top + (view?.height ?? window.innerHeight);
    const above = rect.top - top, below = bottom - rect.bottom;
    const up = above >= below;
    panel.style.left = `${Math.max(10, Math.min(rect.left, window.innerWidth - panel.offsetWidth - 10))}px`;
    panel.style.maxHeight = `${Math.max(0, Math.max(above, below) - 18)}px`;
    panel.style.top = up ? "auto" : `${rect.bottom + 6}px`;
    panel.style.bottom = up ? `${window.innerHeight - rect.top + 6}px` : "auto";
    active!.classList.toggle(s.up, up);
  }
  async function toggle(trigger: HTMLButtonElement) {
    const same = active === trigger;
    close();
    if (same) return;
    active = trigger;
    trigger.ariaExpanded = "true";
    listeners = new AbortController();
    const { signal } = listeners;
    const outside = (e: Event) => {
      const node = e.target as Node;
      if (!panel.contains(node) && !trigger.contains(node)) close();
    };
    document.addEventListener("pointerdown", outside, { signal, capture: true });
    document.addEventListener("focusin", outside, { signal });
    window.addEventListener("resize", place, { signal });
    window.visualViewport?.addEventListener("resize", place, { signal });
    const search = el("input");
    list.ariaLabel = trigger.ariaLabel;
    list.replaceChildren(el("div", s.message, "读取中…"));
    panel.replaceChildren();
    panel.classList.toggle(s.models, trigger === model);
    if (trigger === model) {
      search.type = "search";
      search.ariaLabel = search.placeholder = "搜索模型或渠道商";
      panel.append(el("label", s.search, icon("Search", 16), search));
      if (busy) panel.append(el("div", s.message, "当前轮次结束后可切换模型"));
    } else panel.append(el("div", s.label, "思考程度"));
    panel.append(list);
    if (trigger === model) panel.append(button(s.manage, () => { close(); manage(); }, icon("Settings", 15), "管理模型"));
    root.append(panel);
    place();
    // 手机不主动唤起软键盘，给列表留出选择空间。
    (trigger === model && !matchMedia("(pointer: coarse)").matches ? search : panel).focus({ preventScroll: true });
    try {
      if (trigger === model) {
        const { models } = await rpc.models();
        if (signal.aborted) return;
        search.oninput = () => showModels(models, search.value);
        showModels(models, search.value);
      } else {
        const result = await rpc.efforts();
        if (signal.aborted) return;
        list.replaceChildren(...result.levels.map(level => {
          const row = option(level.name, level.name, level.name === result.current);
          row.title = level.detail;
          return row;
        }));
        if (!result.levels.length) list.append(el("div", s.message, "当前模型不支持调整思考程度"));
      }
      list.querySelector<HTMLElement>('[aria-selected="true"]')?.scrollIntoView({ block: "nearest" });
    } catch (e) {
      if (!signal.aborted) list.replaceChildren(el("div", s.message, (e as Error).message));
    }
  }
  panel.onkeydown = e => {
    if (e.isComposing) return;
    const choices = Array.from(list.querySelectorAll<HTMLButtonElement>("button:enabled"));
    const i = choices.indexOf(document.activeElement as HTMLButtonElement);
    if (e.key === "Escape") {
      active?.focus({ preventScroll: true });
      close();
    } else if (e.key === "Enter" && e.target instanceof HTMLInputElement) choices[0]?.click();
    else if (choices.length && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
      const next = e.key === "ArrowDown" ? (i + 1) % choices.length : (i <= 0 ? choices.length : i) - 1;
      choices[next].focus();
    } else return;
    e.preventDefault();
  };
  return { toggle, update, close };
}
