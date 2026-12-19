import { button, el, iconButton } from "../../lib/dom";
import { icon, logo } from "../icons";
import { sessions } from "./Sessions";
import { sessionTree } from "./Tree";
import s from "./Sidebar.module.css";

export type SideView = "sessions" | "tree" | "archive";

interface Actions {
  create: (cwd: string) => void;
  choose: () => void;
  resume: (path: string, title: string) => void;
  current: (path: string) => void;
  forget: (path: string) => void;
  navigate: (turn: number, edit?: string) => void;
  close: () => void;
  collapse: () => void;
  settings: () => void;
  error: (msg: string) => void;
}

export function sidebar(actions: Actions) {
  const close = iconButton("收起侧栏", icon("Panel", 19), () => {
    if (matchMedia("(max-width: 860px)").matches) actions.close();
    else actions.collapse();
  }, s.close);
  const create = button(s.newBtn, actions.choose, icon("Plus", 18), " 新会话", icon("Chevron", 14));
  create.title = "选择工作区并开始新会话";
  create.setAttribute("aria-haspopup", "dialog");
  const chats = button(s.tabOn, () => show("sessions"), icon("Chat"), " 会话");
  const branches = button("", () => show("tree"), icon("Branch"), " 会话树");
  const archive = button("", () => show("archive"), icon("Archive"), " 归档");
  const list = sessions(actions), tree = sessionTree(actions.navigate);
  tree.root.hidden = true;
  const root = el("aside", s.side,
    el("div", s.top, el("span", s.brand, logo(36), "Sprout"), close), create,
    el("div", s.tabs, chats, branches, archive), list.root, tree.root,
    el("div", s.footer, button("", actions.settings, icon("Settings", 18), "设置")));
  let busy = false;
  function show(view: SideView) {
    chats.classList.toggle(s.tabOn, view === "sessions");
    branches.classList.toggle(s.tabOn, view === "tree");
    archive.classList.toggle(s.tabOn, view === "archive");
    list.root.hidden = view === "tree";
    if (view !== "tree") list.showArchive(view === "archive");
    tree.root.hidden = view !== "tree";
    tree.update(busy, false);
  }
  function update(cwd: string, path: string, running: boolean, snapshot: boolean, finished: boolean, switching: boolean) {
    busy = running || switching;
    create.disabled = busy;
    list.update(cwd, path, running, finished, switching);
    tree.update(busy, snapshot || finished);
  }
  return { root, update, show, refresh: list.load, workspaces: list.workspaces };
}
