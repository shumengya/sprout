import { button, el, iconButton } from "../../lib/dom";
import { icon } from "../icons";
import type { SessionGroup } from "../sidebar/groups";
import s from "./WorkspacePicker.module.css";

export function workspacePicker(host: HTMLElement, create: (cwd: string) => void) {
  const input = el("input");
  input.placeholder = "搜索工作区，或粘贴服务器上的绝对路径";
  input.ariaLabel = "搜索或输入工作区路径";
  input.autofocus = true;
  input.spellcheck = false;
  const list = el("div", s.list);
  const dialog = el("dialog", s.picker,
    el("div", s.head, el("h2", "", "选择工作区"), iconButton("关闭工作区选择", icon("Close", 18), close)),
    el("label", s.search, icon("Search", 17), input), list);
  dialog.ariaLabel = "选择工作区";
  dialog.oncancel = close;
  function close() {
    if (!dialog.isConnected) return;
    dialog.close();
    dialog.remove();
  }
  function choose(cwd: string) {
    close();
    create(cwd);
  }
  function show(groups: SessionGroup[]) {
    input.value = "";
    function render() {
      const query = input.value.trim();
      const rows = groups.filter(g => g.cwd.toLowerCase().includes(query.toLowerCase())).map(g => {
        const row = button(s.row, () => choose(g.cwd), icon("Folder", 18),
          el("span", "", el("strong", "", g.name), el("small", "", g.cwd)),
          g.current ? el("small", s.current, "当前") : icon("Plus", 16));
        row.ariaLabel = `选择 ${g.cwd}`;
        row.title = g.cwd;
        return row;
      });
      if (/^(?:[a-z]:[\\/]|\/|\\\\)/i.test(query) && !groups.some(g => g.cwd === query)) {
        rows.unshift(button(s.row, () => choose(query), icon("Plus", 18),
          el("span", "", el("strong", "", "使用此工作目录"), el("small", "", query))));
      }
      if (rows.length) list.replaceChildren(...rows);
      else list.replaceChildren(el("p", s.empty, "没有匹配的工作区，可输入已有目录的绝对路径。"));
      list.scrollTop = 0;
    }
    input.oninput = render;
    input.onkeydown = e => {
      if (e.isComposing) return;
      if (e.key === "Enter") list.querySelector("button")?.click();
      if (e.key === "ArrowDown") { e.preventDefault(); list.querySelector("button")?.focus(); }
    };
    list.onkeydown = e => {
      if (!(e.target instanceof HTMLButtonElement)) return;
      if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
      e.preventDefault();
      const next = e.key === "ArrowDown" ? e.target.nextElementSibling : e.target.previousElementSibling ?? input;
      if (next instanceof HTMLElement) next.focus();
    };
    render();
    host.append(dialog);
    dialog.showModal();
  }
  return { show, close };
}
