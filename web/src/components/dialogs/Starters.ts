import { button, el, iconButton } from "../../lib/dom";
import { defaults, starterIcons, type Starter } from "../../lib/preferences";
import { icon } from "../icons";
import s from "./Starters.module.css";

export function starterSettings(items: Starter[], update: (items: Starter[]) => void) {
  const root = el("div", s.root);
  let dirty = () => false;

  function apply(next: Starter[], focus: number) {
    items = next;
    update(items);
    list(focus);
  }
  function move(index: number, target: number) {
    const next = items.slice();
    [next[index], next[target]] = [next[target], next[index]];
    apply(next, target);
  }
  function list(focus?: number) {
    dirty = () => false;
    const add = button(s.primary, () => edit(items.length), icon("Plus"), "添加按钮");
    const reset = button("", () => {
      if (window.confirm("用默认的三个快捷按钮替换当前列表？")) apply(defaults.starters, 0);
    }, "恢复默认");
    root.replaceChildren(el("p", s.hint, "显示在新会话输入框下方。点击只会追加提示词，不会自动发送。"),
      el("div", s.actions, add, reset));
    const edits = items.map(({ label, shape, prompt }, i) => {
      const open = button(s.summary, () => edit(i), icon(shape, 19),
        el("span", "", label, el("small", "", prompt)), icon("Pencil", 15));
      open.ariaLabel = open.title = `编辑 ${label}`;
      const up = iconButton(`上移 ${label}`, icon("Arrow"), () => move(i, i - 1));
      const down = iconButton(`下移 ${label}`, icon("Arrow"), () => move(i, i + 1), s.down);
      up.disabled = i === 0;
      down.disabled = i === items.length - 1;
      const remove = iconButton(`删除 ${label}`, icon("Trash"), () => {
        if (window.confirm(`删除快捷按钮「${label}」？`)) apply(items.filter((_, j) => j !== i), i);
      }, s.remove);
      root.append(el("div", s.row, open, up, down, remove));
      return open;
    });
    if (!items.length) root.append(el("p", s.empty, "新会话不显示快捷按钮。"));
    root.append(el("p", s.hint, "快捷按钮只保存在当前浏览器。"));
    if (focus !== undefined) (edits[focus] ?? add).focus();
  }
  function edit(index: number) {
    const item = items[index] ?? { label: "", prompt: "", shape: "Chat" };
    const name = el("input"), prompt = el("textarea");
    name.value = item.label;
    name.placeholder = "例如：编写测试";
    prompt.value = item.prompt;
    prompt.rows = 6;
    prompt.placeholder = "点击按钮时追加到输入框的内容";
    let shape = item.shape;
    dirty = () => name.value !== item.label || prompt.value !== item.prompt || shape !== item.shape;
    const choices = el("div", s.icons);
    for (const key of Object.keys(starterIcons) as Starter["shape"][]) {
      const pick = iconButton(starterIcons[key], icon(key, 18), () => {
        choices.querySelector('[aria-pressed="true"]')!.ariaPressed = "false";
        shape = key;
        pick.ariaPressed = "true";
      });
      pick.ariaPressed = String(shape === key);
      choices.append(pick);
    }
    const save = button(s.primary, () => {
      const next = items.slice();
      next[index] = { label: name.value.trim(), prompt: prompt.value, shape };
      apply(next, index);
    }, "保存按钮");
    function validate() { save.disabled = !name.value.trim() || !prompt.value.trim(); }
    name.oninput = prompt.oninput = validate;
    validate();
    root.replaceChildren(el("label", "", "按钮名称", name), el("div", "", "图标", choices),
      el("label", "", "提示词", prompt), el("div", s.actions, button("", () => list(index), "取消"), save));
    name.focus();
  }
  list();
  return { root, dirty: () => dirty() };
}
