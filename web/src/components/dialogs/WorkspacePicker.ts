import { rpc, type WorkspaceFolder } from "../../api/rpc";
import { button, el, iconButton } from "../../lib/dom";
import { icon } from "../icons";
import type { SessionGroup } from "../sidebar/groups";
import s from "./WorkspacePicker.module.css";

export function workspacePicker(host: HTMLElement, create: (cwd: string) => void) {
  const input = el("input");
  input.ariaLabel = "筛选文件夹或工作区";
  input.spellcheck = false;
  const places = el("div", s.places);
  const trail = el("nav", s.trail);
  trail.ariaLabel = "文件夹路径";
  const list = el("div", s.list);
  const status = el("div", s.error);
  status.role = "alert";
  const selected = el("small");
  let directory = "";
  const confirm = button(s.primary, () => choose(directory), "在此新建会话");
  const footer = el("div", s.footer, selected, button("", close, "取消"), confirm);
  const dialog = el("dialog", s.picker,
    el("div", s.head, el("h2", "", "选择工作区"), iconButton("关闭工作区选择", icon("Close", 18), close)),
    places, trail, el("label", s.search, icon("Search", 17), input), status, list, footer);
  dialog.ariaLabel = "选择工作区";
  dialog.oncancel = close;
  let generation = 0;
  let groups: SessionGroup[], folders: WorkspaceFolder[] | undefined;

  function close() {
    if (!dialog.isConnected) return;
    generation++;
    dialog.close();
    dialog.remove();
  }
  function choose(cwd: string) {
    close();
    create(cwd);
  }
  function render() {
    const query = input.value.trim();
    const matches = (text: string) => text.toLowerCase().includes(query.toLowerCase());
    const rows: HTMLElement[] = [];
    if (folders) {
      for (const f of folders) {
        if (!matches(f.name)) continue;
        const row = button(s.row, () => browse(f.path), icon("Folder", 18), el("strong", "", f.name), icon("Chevron", 15));
        row.ariaLabel = `打开 ${f.name}`;
        row.title = f.path;
        rows.push(row);
      }
    } else {
      for (const g of groups) {
        if (!matches(g.cwd)) continue;
        const row = button(s.row, () => choose(g.cwd), icon("Folder", 18),
          el("span", "", el("strong", "", g.name), el("small", "", g.cwd)),
          g.current ? el("small", s.current, "当前") : icon("Plus", 16));
        row.ariaLabel = `选择 ${g.cwd}`;
        row.title = g.cwd;
        rows.push(el("div", s.recent, row, iconButton(`浏览 ${g.cwd}`, icon("Chevron", 16), () => browse(g.cwd))));
      }
      if (/^(?:[a-z]:[\\/]|\/|\\\\)/i.test(query) && !groups.some(g => g.cwd === query)) {
        rows.unshift(button(s.row, () => choose(query), icon("Plus", 18),
          el("span", "", el("strong", "", "使用此工作目录"), el("small", "", query))));
      }
    }
    list.replaceChildren(...rows);
    if (!rows.length) list.append(el("p", s.empty, query ? "没有匹配项" : "没有子文件夹"));
    list.scrollTop = 0;
  }
  function recent() {
    generation++;
    folders = undefined;
    list.ariaBusy = "false";
    input.value = status.textContent = "";
    input.placeholder = "搜索最近的工作区";
    trail.replaceChildren(el("span", "", "最近工作区"));
    footer.hidden = true;
    render();
  }
  async function browse(path: string) {
    const id = ++generation;
    status.textContent = "";
    confirm.disabled = true;
    list.ariaBusy = "true";
    try {
      const result = await rpc.workspaceFolders(path);
      if (id !== generation) return;
      folders = result.folders;
      const parts = result.trail;
      directory = parts[parts.length - 1].path;
      selected.textContent = selected.title = directory;
      input.value = "";
      input.placeholder = "筛选当前目录下的文件夹";
      const up = iconButton("上一级", icon("Arrow", 16), () => parts.length > 1 ? browse(parts[parts.length - 2].path) : recent());
      const crumbs = el("div", s.crumbs);
      for (const part of parts) {
        if (crumbs.childElementCount) crumbs.append(icon("Chevron", 13));
        crumbs.append(button("", () => browse(part.path), part.name));
      }
      trail.replaceChildren(up, button("", recent, "此电脑"), icon("Chevron", 13), crumbs);
      crumbs.scrollLeft = crumbs.scrollWidth;
      footer.hidden = false;
      render();
    } catch (e) {
      if (id === generation) status.textContent = (e as Error).message;
    } finally {
      if (id === generation) { list.ariaBusy = "false"; confirm.disabled = false; }
    }
  }
  input.oninput = render;
  input.onkeydown = e => {
    if (e.isComposing) return;
    if (e.key === "Enter") list.querySelector("button")?.click();
    if (e.key === "ArrowDown") { e.preventDefault(); list.querySelector("button")?.focus(); }
  };
  list.onkeydown = e => {
    if (!(e.target instanceof HTMLButtonElement) || !["ArrowDown", "ArrowUp"].includes(e.key)) return;
    e.preventDefault();
    const rows = Array.from(list.querySelectorAll<HTMLButtonElement>(`.${s.row}`));
    const index = rows.indexOf(e.target) + (e.key === "ArrowDown" ? 1 : -1);
    if (index < 0) input.focus();
    else rows[index]?.focus();
  };
  function show(items: SessionGroup[]) {
    groups = items;
    recent();
    places.replaceChildren(button("", recent, icon("Clock", 16), "最近"));
    host.append(dialog);
    dialog.showModal();
    rpc.workspaceRoots().then(({ roots, home }) => {
      if (!dialog.isConnected || groups !== items) return;
      if (home) places.append(button("", () => browse(home), icon("Home", 16), "主目录"));
      for (const path of roots) places.append(button("", () => browse(path), icon("Drive", 16), path));
    }, e => { if (dialog.isConnected && groups === items) status.textContent = e.message; });
  }
  return { show, close };
}
