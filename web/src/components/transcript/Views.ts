import type { Preferences } from "../../lib/preferences";
import type { Entry } from "../../state/transcript";
import type { Draft } from "../composer/attachments";
import { transcript } from "./Transcript";

function makeView(path: string, draft: Draft = { text: "", images: [] }) {
  return { path, draft, log: transcript(), entries: [] as Entry[] };
}

// 仅保留最近四个会话的可见块。未发送的草稿独立保留到标签页关闭或会话删除。
export function sessionViews(main: HTMLElement, dock: HTMLElement, useDraft: (draft: Draft) => void) {
  const recent = new Map<string, ReturnType<typeof makeView>>();
  const drafts = new Map<string, Draft>();
  let current = makeView("");
  let visible = current;
  useDraft(current.draft);

  function show(view: typeof current, prefs: Preferences, reset = false) {
    if (visible !== view) {
      visible.log.detach();
      visible = view;
      useDraft(view.draft);
    }
    view.log.update(view.entries, prefs, reset);
    if (view.entries.length && !view.log.root.isConnected) view.log.attach(main, dock);
    if (!view.entries.length && view.log.root.isConnected) view.log.detach();
  }
  function snapshot(path: string, entries: Entry[], prefs: Preferences, reset: boolean, display: boolean) {
    if (path !== current.path || (!path && reset)) {
      if (current.path) recent.set(current.path, current);
      current = visible.path === path && visible !== current ? visible : viewFor(path);
      recent.delete(path);
      if (recent.size > 3) recent.delete(recent.keys().next().value!);
    }
    current.entries = entries;
    if (display) show(current, prefs, reset);
  }
  function update(entries: Entry[], prefs: Preferences) {
    current.entries = entries;
    show(visible, prefs);
  }
  function viewFor(path: string) {
    const view = recent.get(path) ?? makeView(path, drafts.get(path));
    if (path) drafts.set(path, view.draft);
    return view;
  }
  function preview(path: string, prefs: Preferences, fresh = false) {
    show(path === current.path && !fresh ? current : viewFor(path), prefs);
  }
  function forget(path: string) {
    recent.delete(path);
    drafts.delete(path);
  }
  return {
    snapshot, update, preview, forget,
    set switching(value: boolean) { visible.log.root.inert = value; },
    bind(path: string) {
      if (!current.path && current.entries.length) {
        current.path = path;
        drafts.set(path, current.draft);
      }
    },
    get path() { return current.path; },
    get empty() { return !visible.entries.length; },
    dispose() { visible.log.detach(); },
  };
}
