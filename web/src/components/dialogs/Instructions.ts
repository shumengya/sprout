import { rpc } from "../../api/rpc";
import { button, el, iconButton } from "../../lib/dom";
import type { InstructionFile } from "../../protocol/types";
import { icon } from "../icons";
import { documentEditor } from "./DocumentEditor";
import { scopeGroups } from "./ScopeGroups";
import base from "./Settings.module.css";
import s from "./Runtime.module.css";

export function instructionSettings() {
  const list = el("div"), note = el("div", base.note), editor = el("div");
  note.role = "status";
  const refresh = iconButton("刷新说明文件", icon("Refresh", 17), () => load(), s.refresh);
  const intro = el("div", s.intro, "只加载全局和当前工作目录的说明。保存后下一轮生效。", el("div", base.levels, refresh));
  const overview = el("div", "", intro, list);
  const root = el("div", "", note, overview, editor);
  let active: ReturnType<typeof documentEditor> | undefined;
  let busy = false, pending = false;
  function sync(running: boolean) {
    busy = running;
    overview.inert = editor.inert = pending;
    editor.querySelectorAll<HTMLButtonElement>("[data-write]").forEach(b => b.disabled = busy || pending);
  }
  function fail(e: unknown) {
    note.className = base.error;
    note.textContent = (e as Error).message;
  }
  function back() {
    active = undefined;
    overview.hidden = false;
    editor.replaceChildren();
    note.textContent = "";
  }
  function edit(doc: InstructionFile, preview: HTMLElement) {
    note.textContent = "";
    overview.hidden = true;
    active = documentEditor(doc.scope, "AGENTS.md", doc.text, async next => {
      pending = true;
      sync(busy);
      try {
        await rpc.saveInstruction(doc.path, doc.text, next);
        doc.text = next;
        preview.textContent = next || "暂无内容";
        back();
        note.className = base.note;
        note.textContent = "已保存，下轮生效";
      } catch (e) { fail(e); }
      finally { pending = false; sync(busy); }
    }, back);
    editor.replaceChildren(el("code", s.path, doc.path), active.root);
    sync(busy);
    active.input.focus();
  }
  function row(doc: InstructionFile) {
    const preview = el("pre", "", doc.text || "暂无内容");
    const toggle = button(s.fileTitle, () => {
      preview.hidden = !preview.hidden;
      toggle.ariaExpanded = String(!preview.hidden);
    }, icon("Chevron", 15), el("code", "", doc.path));
    toggle.ariaExpanded = "true";
    const action = doc.readOnly ? el("small", base.note, doc.readOnly)
      : button(s.edit, () => edit(doc, preview), icon("Pencil", 15), "编辑");
    return el("div", s.document, el("div", s.toolbar, toggle, action), preview);
  }
  async function load() {
    pending = true;
    sync(busy);
    note.className = base.note;
    note.textContent = "读取中…";
    try {
      const { files } = await rpc.instructions();
      list.replaceChildren(...scopeGroups(files.map(doc => [doc.scope, row(doc)]), "暂无说明文件"));
      note.textContent = "";
    } catch (e) { fail(e); }
    finally { pending = false; sync(busy); }
  }
  void load();
  return { root, sync, dirty: () => active?.dirty() };
}
