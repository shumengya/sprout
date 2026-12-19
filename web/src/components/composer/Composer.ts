import type { Preferences, Starter } from "../../lib/preferences";
import type { Info, QueueItem, WorkflowKind } from "../../protocol/types";
import { el, button } from "../../lib/dom";
import { icon } from "../icons";
import { attachments, type Attachment, type Draft } from "./attachments";
import { quickPicker } from "./QuickPicker";
import { slashMatches } from "./commands";
import s from "./Composer.module.css";

interface Actions {
  submit: (text: string, images: Attachment[]) => Promise<boolean>;
  cancel: () => void;
  unqueue: () => void;
  manageModels: () => void;
  notify: (text: string, error?: boolean) => void;
  workflow: (kind: WorkflowKind, args: string) => void;
}

export function composer(actions: Actions) {
  const root = el("div", s.wrap);
  const queue = el("div", s.queue);
  const menu = el("div", s.menu);
  menu.hidden = true;
  menu.role = "listbox";
  const task = el("div", s.task);
  root.append(task, queue, menu);
  let skills: string[] | undefined, workflow: Info["workflow"];
  const input = el("textarea", s.input);
  input.rows = 1;
  input.ariaLabel = "输入消息";
  let draft: Draft = { text: "", images: [] };
  let running = false, pending = false, modifier = false, switching = false;
  let lastQueue: QueueItem[] | undefined;
  const media = attachments(root, input, () => draft, checkSend);
  const send = button(s.send, submit);
  const stop = button(s.stop, actions.cancel, "停止");
  stop.title = "取消本轮（Esc）";
  const modelName = el("span"), effortName = el("span");
  const model = button(s.model, () => open(model), icon("Model"), modelName, icon("Chevron", 13));
  model.ariaLabel = "切换模型";
  const effort = button(s.effort, () => open(effort), icon("Lightbulb"), effortName, icon("Chevron", 13));
  effort.ariaLabel = effort.title = "思考程度";
  const quick = quickPicker(root, model, effort, actions.manageModels, actions.notify);
  function open(trigger: HTMLButtonElement) {
    menu.hidden = true;
    void quick.toggle(trigger);
  }
  const suggestions = el("div", s.starters);
  let starters: Starter[];
  function starterButton({ label, shape, prompt }: Starter) {
    const btn = button("", () => {
      setText(input.value ? `${input.value}\n${prompt}` : prompt);
      input.focus();
    }, icon(shape), el("span", "", label));
    btn.title = prompt;
    return btn;
  }
  root.append(el("div", s.box, input, el("div", s.toolbar, media.add, media.files, el("span", s.divider),
    model, effort, el("span", s.spacer), stop, send)), suggestions);

  function checkSend() {
    send.disabled = input.disabled || switching || pending || !!draft.reading || (!input.value.trim() && !draft.images.length);
  }
  async function submit() {
    checkSend();
    if (send.disabled) return;
    pending = true;
    checkSend();
    const target = draft, value = input.value, images = target.images.slice();
    try {
      if (await actions.submit(value.trim(), images)) {
        if (target.text === value) target.text = "";
        target.images = target.images.filter(a => !images.includes(a));
        if (draft === target) {
          setText(target.text);
          media.render();
        }
      }
    } finally {
      pending = false;
      checkSend();
    }
  }

  let matches = slashMatches(""), pick = 0;
  function select(i: number) {
    pick = i;
    Array.from(menu.children).forEach((child, j) => {
      child.classList.toggle(s.active, i === j);
      child.ariaSelected = String(i === j);
    });
    menu.children[i]?.scrollIntoView({ block: "nearest" });
  }
  function complete(i: number) {
    const cmd = matches[i];
    setText("/" + cmd.name + (cmd.hint ? " " : ""));
    input.focus();
  }
  function resize() {
    input.style.height = "";
    if (input.value) input.style.height = `${input.scrollHeight}px`;
  }
  function setText(value: string) {
    draft.text = value;
    if (input.value !== value) input.value = value;
    resize();
    checkSend();
    if (!matches.length && !value.startsWith("/")) return;
    matches = slashMatches(value, skills);
    menu.hidden = !matches.length;
    menu.replaceChildren(...matches.map((cmd, i) => {
      const btn = button(s.menuItem, () => complete(i), el("span", s.cmd, `/${cmd.name} ${cmd.hint}`), el("span", s.cmdDesc, cmd.desc));
      btn.role = "option";
      btn.onmouseenter = () => select(i);
      return btn;
    }));
    select(0);
  }
  input.onfocus = () => { menu.hidden = !matches.length; };
  input.oninput = () => setText(input.value);
  input.onkeydown = e => {
    if (e.isComposing || e.keyCode === 229) return;
    const enter = e.key === "Enter" && !e.shiftKey && (!modifier || e.ctrlKey || e.metaKey);
    if (matches.length && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
      e.preventDefault();
      select((pick + (e.key === "ArrowDown" ? 1 : -1) + matches.length) % matches.length);
    } else if (matches.length && (e.key === "Tab" || (enter && input.value !== "/" + matches[pick].name))) {
      e.preventDefault();
      complete(pick);
    } else if (enter) {
      e.preventDefault();
      void submit();
    } else if (e.key === "Escape" && !running && workflow && workflow.kind !== "plan") {
      e.preventDefault();
      actions.workflow(workflow.kind, "stop");
    } else if (e.key === "Escape" && running) {
      e.preventDefault();
      actions.cancel();
    }
  };

  function update(info: Info | null, busy: boolean, empty: boolean, prefs: Preferences, items: QueueItem[], changing: boolean, editingBranch: boolean) {
    if (running !== busy || !send.hasChildNodes()) send.replaceChildren(busy ? "排队" : icon("Arrow", 21));
    if (skills !== info?.skills) {
      skills = info?.skills;
      if (input.value.startsWith("/")) setText(input.value);
    }
    workflow = info?.workflow;
    task.hidden = !workflow;
    task.replaceChildren();
    if (workflow) {
      const { kind, label, path, task: prompt, next } = workflow;
      const title = next ? `下次 ${new Date(next).toLocaleString()}` : label;
      const detail = el("span", "", prompt || path || "");
      detail.title = detail.textContent;
      task.append(el("strong", "", title), detail);
      if (kind === "plan") {
        const review = button("", () => actions.workflow(kind, "run"), "查看计划");
        review.disabled = busy || changing;
        task.append(review);
      }
      const end = button("", () => actions.workflow(kind, "stop"), kind === "plan" ? "退出计划" : "停止任务");
      end.disabled = changing;
      task.append(end);
    }
    quick.update(info, busy, changing);
    running = busy;
    modifier = prefs.modifierEnter;
    switching = changing;
    const disabled = info && !info.available ? info.disabled || "当前不能对话" : "";
    input.placeholder = disabled || (running ? "继续输入以排队，Esc 停止当前任务" : "描述任务，或输入 / 查看命令");
    if (!disabled && workflow?.kind === "plan") input.placeholder = running ? "正在修订计划，Esc 取消本轮" : "输入任务或修改意见，确认计划前只读调研";
    input.readOnly = editingBranch;
    input.disabled = !!disabled;
    media.add.disabled = changing || !!disabled;
    if (starters !== prefs.starters) {
      starters = prefs.starters;
      suggestions.replaceChildren(...starters.map(starterButton));
    }
    suggestions.hidden = !empty || !!workflow || !starters.length;
    suggestions.querySelectorAll("button").forEach(btn => btn.disabled = changing || !!disabled);
    if (!modelName.textContent || model.title !== (info?.model ?? "")) {
      modelName.textContent = info?.model.split("/").slice(1).join("/") || info?.model || "选择模型";
      model.title = info?.model ?? "";
    }
    const level = info?.effort || "思考";
    if (effortName.textContent !== level) effortName.textContent = level;
    stop.hidden = !running;
    send.ariaLabel = running ? "排队" : "发送";
    send.title = `${send.ariaLabel}（${modifier ? "Ctrl / ⌘ + " : ""}Enter）`;
    checkSend();
    if (items === lastQueue) return;
    lastQueue = items;
    queue.hidden = !items.length;
    queue.replaceChildren(el("span", s.queueHead, `排队中 ${items.length} 条，当前步骤完成后发送`),
      ...items.map(q => el("div", s.queueItem, (q.text || "(图片)") + (q.images.length ? ` [${q.images.length} 张图片]` : ""))),
      button(s.link, actions.unqueue, "清空排队"));
  }
  function useDraft(next: Draft) {
    draft = next;
    if (input.value !== next.text) setText(next.text);
    media.render();
  }
  return { root, setText, resize, update, useDraft, paste: media.paste, closePicker: quick.close };
}
