import { rpc } from "../../api/rpc";
import { el, button, iconButton } from "../../lib/dom";
import type { SessionInfo } from "../../protocol/types";
import { icon } from "../icons";
import { groupSessions, shortAge, type SessionGroup } from "./groups";
import s from "./Sidebar.module.css";

interface Actions {
  create: (cwd: string) => void;
  resume: (path: string, title: string) => void;
  current: (path: string) => void;
  forget: (path: string) => void;
  error: (msg: string) => void;
  close: () => void;
}

const openKey = "sprout.sidebar.open";
function loadOpen(): Set<string> | null {
  try {
    const v = localStorage.getItem(openKey);
    return v ? new Set(JSON.parse(v) as string[]) : null;
  } catch { return null; }
}

export function sessions(actions: Actions) {
  const search = el("input");
  search.placeholder = "搜索会话";
  const list = el("div", s.list);
  const root = el("div", s.body, el("label", s.search, icon("Search"), search), list);
  let items: SessionInfo[] = [], groups: SessionGroup[] = [];
  let active = "", cwd = "", busy = false, generation = 0;
  let archived = false, switching = false;
  let recent: SessionInfo[] = [];
  let open = loadOpen();
  const rows = new Map<string, HTMLDivElement>();
  function load() {
    const id = ++generation;
    rpc.listSessions(true, archived).then(result => {
      if (generation !== id) return;
      items = result.sessions;
      if (!archived) recent = items;
      const current = items.find(x => x.current);
      if (current) actions.current(current.path);
      groups = groupSessions(items, cwd);
      render();
    }, e => { if (generation === id) actions.error(e.message); });
  }
  function rename(x: SessionInfo, row: HTMLElement) {
    const input = el("input");
    input.placeholder = "名字（留空清除）";
    input.value = x.name;
    const form = el("form", s.rename, input, el("button", "", "保存"), button("", render, "取消"));
    form.onsubmit = e => {
      e.preventDefault();
      rpc.rename(x.path, input.value.trim()).then(load, err => actions.error(err.message));
    };
    row.replaceChildren(form);
    input.focus();
  }
  function remove(x: SessionInfo) {
    if (!window.confirm(`删除会话「${x.name || x.prompt || x.id}」？会话文件和它的图片一起删除，不能恢复。`)) return;
    rpc.remove(x.path).then(() => { actions.forget(x.path); load(); }, e => actions.error(e.message));
  }
  function updateRow(row: HTMLDivElement, current: boolean) {
    row.classList.toggle(s.current, current);
    const main = row.querySelector<HTMLButtonElement>(`.${s.itemMain}`);
    if (main) {
      main.disabled = archived || (busy && !current);
      const move = row.querySelector<HTMLButtonElement>("button[data-move]")!;
      move.hidden = current;
      move.disabled = busy;
      main.ariaCurrent = current ? "true" : null;
      row.querySelector<HTMLButtonElement>('button[aria-label="删除"]')!.hidden = current;
    }
  }
  function sessionRow(x: SessionInfo) {
    const main = button(s.itemMain, () => x.path === active ? actions.close() : actions.resume(x.path, x.name || x.prompt || x.id),
      el("span", s.itemTitle, x.name || x.prompt || "（空会话）"), el("span", s.itemAge, shortAge(x.updated)));
    main.title = `${x.prompt}\n${x.turns} 轮 · ${x.model}`;
    const row = el("div", s.item, main);
    const move = iconButton(archived ? "移回会话" : "归档会话", icon(archived ? "Refresh" : "Archive", 14), () => {
      move.disabled = true;
      (archived ? rpc.unarchive(x.path) : rpc.archive(x.path)).then(load, e => {
        move.disabled = busy;
        actions.error(e.message);
      });
    });
    move.dataset.move = "";
    row.append(el("div", s.actions, move,
      iconButton("重命名", icon("Pencil", 14), () => rename(x, row)),
      iconButton("删除", icon("Trash", 14), () => remove(x))));
    rows.set(x.path, row);
    updateRow(row, active === x.path);
    return row;
  }
  function toggle(group: SessionGroup) {
    open ??= new Set(groups.filter(g => g.current).map(g => g.key));
    if (open.has(group.key)) open.delete(group.key);
    else open.add(group.key);
    try { localStorage.setItem(openKey, JSON.stringify([...open])); } catch { /* 当前页面仍生效。 */ }
    render();
  }
  function render() {
    const q = search.value.trim().toLowerCase();
    const fragment = document.createDocumentFragment();
    rows.clear();
    for (const g of groups) {
      const matches = q ? g.sessions.filter(x => [x.name, x.prompt, x.id].join("\n").toLowerCase().includes(q)) : g.sessions;
      if (q && !matches.length) continue;
      const expanded = !!q || (open ? open.has(g.key) : g.current);
      const arrow = el("span", s.chevron, icon("Chevron", 13));
      arrow.classList.toggle(s.chevronOpen, expanded);
      const group = button(s.groupToggle, () => toggle(g), arrow, icon("Folder"), el("span", s.groupName, g.name));
      if (g.hint) group.append(el("span", s.groupHint, g.hint));
      group.ariaExpanded = String(expanded);
      const head = el("div", s.groupHead, group);
      head.title = g.cwd;
      if (g.current && !archived) head.classList.add(s.groupCurrent);
      else head.append(el("span", s.groupCount, String(matches.length)));
      if (!archived && (g.current || g.sessions[0]?.cwd)) {
        const add = iconButton(`在 ${g.cwd} 新建会话`, icon("Plus", 15), () => actions.create(g.cwd), s.groupAdd);
        add.disabled = busy || switching;
        head.append(add);
      }
      const block = el("div", s.group, head);
      if (expanded && !matches.length) block.append(el("div", s.groupEmpty, archived ? "没有归档会话" : "还没有会话"));
      if (expanded) for (const x of matches) block.append(sessionRow(x));
      fragment.append(block);
    }
    if (!fragment.childElementCount) fragment.append(el("div", s.empty, items.length ? "没有匹配的会话" : "还没有会话"));
    list.replaceChildren(fragment);
  }
  search.oninput = render;
  function update(dir: string, path: string, disabled: boolean, reload: boolean, pending: boolean) {
    if (dir !== cwd) {
      const changed = !!cwd;
      cwd = dir;
      groups = groupSessions(items, dir);
      if (changed) {
        const current = groups.find(g => g.current);
        if (current) open?.add(current.key);
        search.value = "";
      }
      render();
    }
    const prev = active;
    active = path;
    if (busy !== disabled || switching !== pending) {
      busy = disabled;
      switching = pending;
      for (const add of list.querySelectorAll<HTMLButtonElement>(`.${s.groupAdd}`)) add.disabled = busy || switching;
      for (const [key, row] of rows) updateRow(row, active === key);
    } else if (prev !== path) {
      const old = rows.get(prev), next = rows.get(path);
      if (old) updateRow(old, false);
      if (next) updateRow(next, true);
    }
    if (reload || !generation) load();
  }
  function showArchive(on: boolean) {
    if (on === archived) return;
    archived = on;
    search.placeholder = on ? "搜索归档会话" : "搜索会话";
    groups = [];
    items = [];
    rows.clear();
    list.replaceChildren();
    load();
  }
  function workspaces() {
    return groupSessions(recent.filter(x => x.cwd), cwd).sort((a, b) => Number(b.current) - Number(a.current));
  }
  return { root, update, showArchive, load, workspaces };
}
