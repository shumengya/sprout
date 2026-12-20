import { button, el, iconButton } from "../lib/dom";
import type { Preferences } from "../lib/preferences";
import type { Info } from "../protocol/types";
import { icon, seedling } from "./icons";
import { sidebarDivider } from "./SidebarDivider";
import { baseName } from "./sidebar/groups";
import s from "../App.module.css";

export function shell(actions: { update: (patch: Partial<Preferences>) => void; open: () => void; cron: () => void; settings: () => void; workspace: () => void; theme: () => void }) {
  const side = el("div", s.sideWrap);
  const divider = sidebarDivider(side, "sidebarWidth", actions.update);
  const scrim = el("div", s.scrim);
  scrim.hidden = true;
  scrim.onclick = () => drawer(false);
  const name = el("span", "", "工作区");
  const cwd = button(s.cwd, actions.workspace, icon("Folder", 17), name);
  const notices = button(s.notices, actions.workspace);
  notices.hidden = true;
  const theme = button("", actions.theme, el("span", s.sun, icon("Sun", 18)), el("span", s.moon, icon("Moon", 18)));
  theme.title = "切换浅色 / 深色（/theme）";
  theme.ariaLabel = "切换浅色 / 深色";
  const header = el("header", s.header, iconButton("打开侧栏", icon("Panel", 19), actions.open, s.menu), cwd, notices,
    iconButton("定时任务", icon("Clock", 18), actions.cron), theme, iconButton("设置", icon("Settings", 19), actions.settings, s.menu));
  const banner = el("div", s.banner);
  banner.hidden = true;
  const welcome = el("div", s.welcome, seedling(), el("h1", "", "今天想做点什么？"));
  const dock = el("div", s.landing, welcome);
  const loading = el("div", s.loading);
  const main = el("main", s.main, header, banner, loading, dock);
  const toast = el("div", s.toast);
  toast.role = "status";
  toast.hidden = true;
  const root = el("div", s.app, side, divider.root, scrim, main, toast);
  let timer = 0;
  function drawer(open: boolean) {
    side.classList.toggle(s.drawerOpen, open);
    scrim.hidden = !open;
  }
  function layout({ collapsed, compact, contentWidth, sidebarWidth }: Preferences, empty: boolean, title?: string) {
    root.classList.toggle(s.collapsed, collapsed);
    root.toggleAttribute("data-compact", compact);
    divider.sync(sidebarWidth);
    main.style.setProperty("--content-w", contentWidth === "full" ? "100%" : `${contentWidth}px`);
    loading.hidden = !title;
    if (title) loading.textContent = title;
    welcome.hidden = !empty;
    dock.className = empty ? s.landing : s.dock;
  }
  function headerInfo(info: Info) {
    const base = baseName(info.cwd);
    document.title = base ? `${base} · Sprout` : "Sprout";
    cwd.title = info.cwd;
    name.textContent = base || "工作区";
    const messages = info.notices ?? [];
    notices.hidden = !messages.length;
    notices.ariaLabel = `${messages.length} 条启动提示`;
    notices.title = messages.join("\n");
    notices.replaceChildren(icon("Info"), String(messages.length));
    banner.hidden = info.available;
    banner.textContent = info.available ? "" : info.disabled || "当前不能对话";
  }
  function notify(text: string, error = false) {
    if (!text) return;
    clearTimeout(timer);
    toast.textContent = text;
    toast.classList.toggle(s.toastError, error);
    toast.hidden = false;
    timer = window.setTimeout(() => { toast.hidden = true; }, error ? 6000 : 3500);
  }
  function login() {
    root.replaceChildren(el("div", s.gate, el("h1", "", "需要登录"),
      el("p", "", "请用启动 ", el("code", "", "sprout web"), " 时终端里打印的地址打开（地址里带着登录令牌）。"),
      el("p", "", "重启 sprout web 后令牌会变，旧页面需要用新地址重新打开。")));
  }
  return { root, main, side, dock, layout, drawer, headerInfo, notify, login, dispose: () => clearTimeout(timer) };
}
