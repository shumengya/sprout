import { rpc } from "../../api/rpc";
import { el, button } from "../../lib/dom";
import type { Tree } from "../../protocol/types";
import s from "./Sidebar.module.css";

export function sessionTree(navigate: (turn: number, edit?: string) => void) {
  const list = el("div", s.list);
  const hint = el("div", s.hint, "所有分支都在同一个会话里，切换后原来的对话随时能切回。");
  const root = el("div", s.body, hint, list);
  let version = 0, busy = false, dirty = true;
  function render(tree: Tree) {
    const parents = new Map(tree.nodes.map(n => [n.turn, n.parent]));
    const path = new Set<number>();
    for (let i = tree.current; i > 0; i = parents.get(i) ?? 0) path.add(i);
    const depth = new Map<number, number>([[0, -1]]);
    function level(turn: number): number {
      if (!depth.has(turn)) depth.set(turn, level(parents.get(turn) ?? 0) + 1);
      return depth.get(turn)!;
    }
    list.replaceChildren(...tree.nodes.map(n => {
      const row = el("div", s.node);
      row.classList.toggle(s.onPath, path.has(n.turn));
      row.style.paddingLeft = `${8 + Math.min(level(n.turn), 12) * 12}px`;
      const prompt = el("div", s.nodePrompt, `${n.turn}. ${n.prompt || "（图片）"}`);
      prompt.title = n.prompt;
      const resume = button("", () => navigate(n.turn), "从这里继续");
      const edit = button("", () => navigate(n.parent, n.prompt), "改问这一轮");
      if (n.turn === tree.current) {
        prompt.append(el("span", s.here, " ← 当前"));
        resume.dataset.current = "";
      }
      resume.disabled = busy || n.turn === tree.current;
      edit.disabled = busy;
      row.append(prompt);
      if (n.reply) row.append(el("div", s.nodeReply, n.reply));
      row.append(el("div", s.nodeActions, resume, edit));
      return row;
    }));
  }
  function update(disabled: boolean, invalidate: boolean) {
    if (busy !== disabled) {
      busy = disabled;
      list.querySelectorAll("button").forEach(btn => btn.disabled = busy || btn.hasAttribute("data-current"));
    }
    if (invalidate) {
      version++;
      dirty = true;
      list.replaceChildren(el("div", s.empty, "读取中…"));
    }
    if (!dirty || root.hidden) return;
    dirty = false;
    const id = version;
    rpc.tree().then(tree => { if (id === version) render(tree); }, e => {
      if (id === version) {
        dirty = true;
        list.replaceChildren(el("div", s.empty, e.message));
      }
    });
  }
  return { root, update };
}
