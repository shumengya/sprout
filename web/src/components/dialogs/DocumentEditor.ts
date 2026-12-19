import { button, el } from "../../lib/dom";
import { icon } from "../icons";
import base from "./Settings.module.css";
import s from "./Runtime.module.css";

export function documentEditor(scope: string, name: string, text: string, saveText: (next: string) => void, back: () => void) {
  const input = el("textarea", s.editor);
  input.ariaLabel = name;
  input.spellcheck = false;
  input.value = text;
  const initial = input.value;
  const dirty = () => input.value !== initial;
  const save = button(s.save, () => {
    const next = text.includes("\r\n") ? input.value.replaceAll("\n", "\r\n") : input.value;
    saveText(next);
  }, icon("Check", 15), "保存");
  save.title = "保存（Ctrl / ⌘ + S）";
  save.dataset.write = "";
  const cancel = button("", () => {
    if (!dirty() || window.confirm("放弃未保存的修改？")) back();
  }, "取消");
  const status = el("small", base.note);
  input.oninput = () => { status.textContent = dirty() ? "未保存" : ""; };
  input.onkeydown = e => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
      e.preventDefault();
      if (!e.repeat && !input.closest("[inert]")) save.click();
    }
  };
  const actions = el("div", base.levels, cancel, save);
  const header = el("div", s.toolbar, el("div", s.name, el("span", "", scope === "项目" ? "项目级" : scope), el("code", "", name), status), actions);
  const root = el("div", "", header, input);
  return { root, input, dirty };
}
