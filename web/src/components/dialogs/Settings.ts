import { button, el, iconButton } from "../../lib/dom";
import { defaults, widthRange, type Preferences } from "../../lib/preferences";
import type { Theme } from "../../lib/theme";
import type { Info } from "../../protocol/types";
import { icon } from "../icons";
import { sidebarDivider } from "../SidebarDivider";
import { instructionSettings } from "./Instructions";
import { memorySettings } from "./Memory";
import { contextSettings, agentSettings } from "./Session";
import { modelSettings } from "./Models";
import { runtimeSettings } from "./Runtime";
import { starterSettings } from "./Starters";
import s from "./Settings.module.css";

const pages = {
  appearance: ["外观", "Sun"], chat: ["对话", "Chat"], starters: ["快捷按钮", "Lightbulb"],
  model: ["模型", "Model"], workspace: ["工作区", "Folder"],
  context: ["上下文", "Code"], memory: ["记忆", "Book"], agents: ["子代理", "Branch"],
  tools: ["工具", "Code"], plugins: ["插件", "Plug"],
  mcp: ["MCP", "Plug"], skills: ["Skills", "Book"], hooks: ["Hooks", "Hook"], instructions: ["AGENTS.md", "File"],
} as const;
export type SettingsPage = keyof typeof pages;
const themes = { system: "跟随系统", light: "浅色", dark: "深色" };

interface Actions {
  close: () => void;
  update: (patch: Partial<Preferences>) => void;
  changeTheme: (theme: Theme) => void;
}

function workspace(section: HTMLElement, info: Info | null) {
  if (!info) return section.append(el("p", "", "连接中…"));
  if (info.notices.length) section.append(el("div", s.notices, el("strong", "", "启动提示"), ...info.notices.map(n => el("div", "", n))));
  const list = el("dl");
  for (const [key, value] of [["工作目录", info.cwd], ["数据目录", info.dataDir], ["当前模型", info.model], ["Sprout 版本", info.version]]) {
    list.append(el("dt", "", key), el("dd", "", value));
  }
  section.append(list, el("h3", "", `可用工具 · ${info.tools.length}`), el("div", s.tools, ...info.tools.map(n => el("code", "", n))));
}

export function settings(actions: Actions) {
  const title = el("h2", "", "设置");
  title.id = "settings-title";
  const nav = el("nav", s.nav, title);
  nav.ariaLabel = "设置分类";
  const divider = sidebarDivider(nav, "settingsWidth", actions.update);
  const section = el("section", s.content);
  function close() {
    if ((memory?.dirty() || instructions?.dirty() || starters?.dirty()) && !window.confirm("放弃未保存的修改并关闭设置？")) return;
    starters = undefined;
    actions.close();
  }
  const dialog = el("dialog", s.dialog, el("div", s.layout, nav, divider.root, iconButton("关闭设置", icon("Close", 20), close, s.close), section));
  dialog.setAttribute("aria-labelledby", title.id);
  dialog.oncancel = e => { e.preventDefault(); close(); };
  dialog.onclick = e => { if (e.target === dialog) close(); };
  const tabs = new Map<SettingsPage, HTMLButtonElement>();
  for (const page of Object.keys(pages) as SettingsPage[]) {
    const [label, shape] = pages[page];
    const btn = button("", () => select(page), icon(shape, 18), label);
    tabs.set(page, btn);
    nav.append(btn);
  }
  let current: SettingsPage, prefs: Preferences, theme: Theme, info: Info | null, busy: boolean;
  let models: ReturnType<typeof modelSettings> | undefined;
  let instructions: ReturnType<typeof instructionSettings> | undefined;
  let memory: ReturnType<typeof memorySettings> | undefined;
  let starters: ReturnType<typeof starterSettings> | undefined;
  let runtime: ReturnType<typeof runtimeSettings> | undefined;
  function toggle(key: "expandThinking" | "previewTools" | "showUsage", label: string, hint: string) {
    const input = el("input");
    input.type = "checkbox";
    input.role = "switch";
    input.ariaLabel = label;
    input.checked = prefs[key];
    input.onchange = () => actions.update({ [key]: input.checked });
    section.append(el("label", s.row, el("span", "", label, el("small", "", hint)), input));
  }
  function widthSetting() {
    const slider = el("input");
    slider.type = "range";
    slider.ariaLabel = "内容宽度";
    slider.min = String(widthRange.min);
    slider.step = String(widthRange.step);
    // 最后一格取消最大宽度限制，窗口变化时仍铺满。
    slider.max = String(widthRange.max + widthRange.step);
    const value = el("output");
    const reset = button("", () => change(defaults.contentWidth), "默认");
    const full = button("", () => change("full"), "铺满");
    function display(width: Preferences["contentWidth"]) {
      slider.value = width === "full" ? slider.max : String(width);
      slider.ariaValueText = value.value = width === "full" ? "铺满" : `${width} px`;
      reset.ariaPressed = String(width === defaults.contentWidth);
      full.ariaPressed = String(width === "full");
    }
    function change(width: Preferences["contentWidth"]) {
      display(width);
      actions.update({ contentWidth: width });
    }
    slider.oninput = () => change(slider.value === slider.max ? "full" : slider.valueAsNumber);
    display(prefs.contentWidth);
    return el("div", s.widthSetting, el("div", s.row, el("span", "", "内容宽度", value),
      el("div", s.segment, reset, full)), slider, el("small", "", "同步调整对话正文和输入框的最大宽度"));
  }
  function select(page: SettingsPage) {
    current = page;
    models = undefined;
    for (const [key, tab] of tabs) tab.ariaCurrent = key === page ? "page" : null;
    section.ariaLabel = pages[page][0];
    section.scrollTop = 0;
    section.replaceChildren(el("h2", "", pages[page][0]));
    if (page === "starters") {
      starters ??= starterSettings(prefs.starters, items => actions.update({ starters: items }));
      section.append(starters.root);
      return;
    }
    if (page === "workspace") return workspace(section, info);
    if (page === "context") return contextSettings(section);
    if (page === "agents") return agentSettings(section);
    if (page === "instructions") {
      instructions ??= instructionSettings();
      instructions.sync(busy);
      section.append(instructions.root);
      return;
    }
    if (page === "memory") {
      memory ??= memorySettings();
      memory.sync(busy);
      section.append(memory.root);
      return;
    }
    if (page === "tools" || page === "plugins" || page === "mcp" || page === "skills" || page === "hooks") {
      runtime ??= runtimeSettings();
      section.append(runtime.open(page, busy));
      return;
    }
    if (page === "model") {
      models = modelSettings(section);
      return models(info, busy);
    }
    if (page === "appearance") {
      const choices = el("div", s.themes);
      for (const t of Object.keys(themes) as Theme[]) {
        const preview = el("span", s.preview, el("i"), el("i"));
        preview.dataset.preview = t;
        preview.ariaHidden = "true";
        const btn = button("", () => actions.changeTheme(t), preview, themes[t]);
        btn.ariaPressed = String(t === theme);
        if (t === theme) btn.append(icon("Check"));
        choices.append(btn);
      }
      const density = el("div", s.segment, ...[false, true].map(compact => {
        const btn = button("", () => actions.update({ compact }), compact ? "紧凑" : "标准");
        btn.ariaPressed = String(prefs.compact === compact);
        return btn;
      }));
      const sizes = el("div", s.segment, ...[14, 16, 18].map(fontSize => {
        const btn = button("", () => actions.update({ fontSize }), String(fontSize));
        btn.ariaPressed = String(prefs.fontSize === fontSize);
        return btn;
      }));
      section.append(el("h3", "", "主题"), choices, el("div", s.row, "界面密度", density),
        el("div", s.row, "对话字号", sizes));
      section.append(widthSetting());
      const sample = el("div", s.sample, "你好，我是 Sprout。", el("code", "", 'console.log("Hello")'));
      sample.style.fontSize = `${prefs.fontSize}px`;
      section.append(sample);
    } else {
      const shortcut = el("select", "", new Option("Enter", "enter"), new Option("Ctrl / ⌘ + Enter", "modifier"));
      shortcut.value = prefs.modifierEnter ? "modifier" : "enter";
      shortcut.onchange = () => actions.update({ modifierEnter: shortcut.value === "modifier" });
      section.append(el("label", s.row, "发送快捷键", shortcut));
      toggle("expandThinking", "展开思考内容", "思考结束后默认显示全文");
      toggle("previewTools", "预览工具结果", "收起时显示部分输出和文件改动");
      toggle("showUsage", "显示用量", "在输入框下方显示 Token、上下文占用和速度");
    }
    section.append(el("p", s.note, "这些偏好只保存在当前浏览器。"));
  }
  function sync(next: Preferences, mode: Theme, nextInfo: Info | null, running: boolean) {
    // 调宽时保留正在拖动的滑块。
    const appearance = prefs?.compact !== next.compact || prefs?.fontSize !== next.fontSize || theme !== mode;
    const changed = info !== nextInfo || busy !== running;
    divider.sync(next.settingsWidth);
    prefs = next;
    theme = mode;
    info = nextInfo;
    busy = running;
    if (!dialog.isConnected) return;
    if (changed && models) models(info, busy);
    if (changed && runtime) runtime.sync(busy);
    if (changed && instructions) instructions.sync(busy);
    if (changed && memory) memory.sync(busy);
    if ((changed && current === "workspace") || (appearance && current === "appearance")) {
      const focus = Array.from(section.querySelectorAll("button,input")).indexOf(document.activeElement!);
      const scroll = section.scrollTop;
      select(current);
      section.querySelectorAll<HTMLElement>("button,input")[focus]?.focus({ preventScroll: true });
      section.scrollTop = scroll;
    }
  }
  function show(parent: HTMLElement, page = current) {
    select(page);
    parent.append(dialog);
    dialog.showModal();
    tabs.get(page)?.focus();
  }
  function hide() {
    dialog.close();
    dialog.remove();
    runtime = undefined;
    memory = undefined;
    instructions = undefined;
  }
  return { show, hide, sync };
}
