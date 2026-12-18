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
  function snapshot(path: string, entries: Entry[], prefs: Preferences, reset: boolean) {
    if (path !== current.path || (!path && reset)) {
      if (current.path) recent.set(current.path, current);
      if (current.draft.text || current.draft.images.length) drafts.set(current.path, current.draft);
      if (!current.path && !path && reset) drafts.delete("");
      current = recent.get(path) ?? makeView(path, drafts.get(path));
      recent.delete(path);
      drafts.delete(path);
      if (recent.size > 3) recent.delete(recent.keys().next().value!);
    }
    current.entries = entries;
    show(current, prefs, reset);
  }
  function update(entries: Entry[], prefs: Preferences) {
    current.entries = entries;
    show(visible, prefs);
  }
  function preview(path: string, prefs: Preferences) {
    show(recent.get(path) ?? current, prefs);
  }
  function forget(path: string) {
    recent.delete(path);
    drafts.delete(path);
  }
  return {
    snapshot, update, preview, forget,
    set switching(value: boolean) { visible.log.root.inert = value; },
    bind(path: string) { if (!current.path && current.entries.length) current.path = path; },
    get path() { return current.path; },
    get empty() { return !visible.entries.length; },
    dispose() { visible.log.detach(); },
  };
}
