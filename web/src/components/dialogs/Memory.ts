import { rpc } from "../../api/rpc";
import { button, el } from "../../lib/dom";
import type { MemoryScope } from "../../protocol/types";
import { icon } from "../icons";
import { documentEditor } from "./DocumentEditor";
import { scopeGroups } from "./ScopeGroups";
import base from "./Settings.module.css";
import s from "./Runtime.module.css";

export function memorySettings() {
  const scopes = el("div"), editor = el("div"), note = el("p", base.note);
  const cancel = button("", () => rpc.cancel().catch(fail), "取消整理");
  cancel.hidden = true;
  note.role = "status";
  const root = el("div", "", scopes, editor, note, el("div", base.levels, cancel));
  let busy = false, pending = false;
  let active: ReturnType<typeof documentEditor> | undefined;
  function sync(running: boolean) {
    busy = running;
    scopes.inert = pending || busy;
    editor.inert = pending;
    editor.querySelectorAll("button[data-write]").forEach(b => (b as HTMLButtonElement).disabled = busy || pending);
  }
  function fail(e: Error) { note.className = base.error; note.textContent = e.message; }
  async function run(action: () => Promise<string>) {
    pending = true;
    sync(busy);
    note.className = base.note;
    note.textContent = "处理中…";
    try { note.textContent = await action(); }
    catch (e) { fail(e as Error); }
    finally { pending = false; cancel.hidden = true; sync(busy); }
  }
  async function list() {
    const { scopes: items } = await rpc.memories();
    scopes.replaceChildren(...scopeGroups(items.map(item => [item.scope, group(item)]), "当前没有可用的记忆目录"));
    editor.replaceChildren();
    return "";
  }
  function group(item: MemoryScope) {
    const { scope, enabled, auto, files, dir } = item;
    function toggle(label: string, checked: boolean, key: "enabled" | "auto") {
      const input = el("input");
      input.type = "checkbox";
      input.role = "switch";
      input.checked = checked;
      input.ariaLabel = scope + label;
      input.onchange = () => run(async () => {
        await rpc.setMemory(scope, key === "enabled" ? { enabled: input.checked } : { auto: input.checked });
        await list();
        return "已更新" + scope + label;
      }).then(() => { if (input.isConnected) input.checked = checked; });
      return el("label", base.row, label, input);
    }
    const organize = button("", () => run(async () => {
      cancel.hidden = false;
      const result = await rpc.organizeMemory(scope);
      await list();
      return result.notice;
    }), "立即整理");
    organize.disabled = !enabled;
    const buttons = files.map(name => {
      const open = button(s.fileRow, () => run(() => edit(scope, name)).then(() => active?.input.focus()), icon("File", 16), el("code", "", name),
        el("span", s.edit, icon("Pencil", 15), "编辑"));
      open.ariaLabel = name;
      return open;
    });
    return el("div", s.block, el("code", s.path, dir), toggle("启用记忆", enabled, "enabled"),
      toggle("启动终端时自动整理", auto, "auto"), ...buttons, el("div", base.levels, organize));
  }
  async function edit(scope: string, name: string) {
    const { text } = await rpc.readMemory(scope, name);
    scopes.hidden = true;
    function back() { active = undefined; scopes.hidden = false; editor.replaceChildren(); note.textContent = ""; }
    active = documentEditor(scope, name, text, next => run(async () => {
      await rpc.saveMemory(scope, name, text, next);
      back();
      return "已保存，下轮生效";
    }), back);
    const remove = button(base.error, () => {
      if (!window.confirm(`删除${scope}记忆 ${name}？请同步检查索引引用。`)) return;
      void run(async () => {
        await rpc.deleteMemory(scope, name);
        back();
        await list();
        return "已删除";
      });
    }, "删除文件");
    remove.dataset.write = "";
    editor.replaceChildren(active.root, el("div", base.levels, remove));
    return "";
  }
  void run(list);
  return { root, sync, dirty: () => active?.dirty() };
}
