import { connectEvents } from "./api/events";
import { rpc } from "./api/rpc";
import { composer } from "./components/composer/Composer";
import { submitter } from "./components/composer/submit";
import { requestDialog } from "./components/dialogs/RequestDialog";
import { settings, type SettingsPage } from "./components/dialogs/Settings";
import { shell } from "./components/Shell";
import { sidebar } from "./components/sidebar/Sidebar";
import { statusBar } from "./components/status/StatusBar";
import { sessionViews } from "./components/transcript/Views";
import { readPreferences, savePreferences, type Preferences } from "./lib/preferences";
import { applyTheme, readTheme, saveTheme, type Theme } from "./lib/theme";
import { initialState, reducer, type Action } from "./state/app";
import { busyLabel } from "./state/transcript";

interface Switch {
  path: string;
  branch?: number;
  edit?: string;
}

export function mountApp(host: HTMLElement) {
  let state = initialState;
  let prefs = readPreferences(), theme = readTheme();
  let pending: Switch | undefined;
  let contextWindow = 0, settingsOpen = false;
  let request: HTMLElement | undefined;
  const busy = () => state.t.running || state.compacting;
  const system = matchMedia("(prefers-color-scheme: dark)");
  const apply = () => applyTheme(theme);
  system.addEventListener("change", apply);
  apply();

  const ui = shell({ open: openSidebar, settings: () => openSettings("appearance"), workspace: () => openSettings("workspace"), theme: toggleTheme });
  const error = (message: string) => ui.notify(message, true);
  const dialog = settings({ close() { dialog.hide(); settingsOpen = false; }, update: configure, changeTheme });
  const status = statusBar();
  const create = () => changeSession({ path: "" });
  const side = sidebar({
    create, resume: path => changeSession({ path }),
    navigate: (branch, edit) => changeSession({ path: views.path, branch, edit }),
    current(path) { views.bind(path); syncSidebar(); },
    forget: path => views.forget(path), close: () => ui.drawer(false), collapse: () => configure({ collapsed: true }),
    settings: () => openSettings("appearance"), error,
  });
  const box = composer({
    submit: submitter({ busy, create, compacting: on => dispatch({ type: "compacting", on }), settings: openSettings,
      sidebar(view) { side.show(view); openSidebar(); }, theme: toggleTheme, notify: ui.notify }),
    cancel: () => rpc.cancel().catch(e => error(e.message)), unqueue: () => rpc.unqueue().catch(e => error(e.message)),
    model: () => openSettings("model"),
  });
  ui.side.append(side.root);
  ui.dock.append(box.root, status.root);
  host.replaceChildren(ui.root);
  const views = sessionViews(ui.main, ui.dock, box.useDraft);

  function configure(patch: Partial<Preferences>) {
    prefs = { ...prefs, ...patch };
    savePreferences(prefs);
    views.update(state.t.entries, prefs);
    syncControls();
  }
  function changeTheme(value: Theme) {
    theme = value;
    saveTheme(theme);
    dialog.sync(prefs, theme, state.info, busy() || !!pending);
  }
  function toggleTheme() { changeTheme(document.documentElement.dataset.theme === "dark" ? "light" : "dark"); }
  function openSidebar() {
    if (matchMedia("(max-width: 860px)").matches) ui.drawer(true);
    else configure({ collapsed: false });
  }
  function openSettings(page: SettingsPage) {
    if (request) return;
    ui.drawer(false);
    settingsOpen = true;
    dialog.show(ui.root, page);
  }
  function syncRequest() {
    request?.remove();
    request = undefined;
    ui.main.inert = ui.side.inert = state.requests.length > 0;
    if (state.requests.length) {
      if (settingsOpen) dialog.hide();
      request = requestDialog(state.requests[0], error);
      ui.root.append(request);
      request.querySelector<HTMLElement>("input,select,button")?.focus();
    } else if (settingsOpen) dialog.show(ui.root);
  }
  function syncStatus() {
    const t = state.t;
    status.update(state.conn, pending ? "切换中…" : busyLabel(t, state.compacting),
      prefs.showUsage && !views.empty && !pending, t.usage, t.ctxTokens, contextWindow, t.speed);
  }
  function syncControls() {
    views.switching = !!pending;
    ui.layout(prefs.collapsed, prefs.wide, views.empty);
    box.update(state.info, busy(), views.empty, prefs.modifierEnter, state.queue, !!pending);
    dialog.sync(prefs, theme, state.info, busy() || !!pending);
    syncStatus();
  }
  function syncSidebar(snapshot = false, finished = false) {
    if (state.info) side.update(state.info.cwd, pending?.path ?? views.path, busy(), snapshot, finished);
  }

  // 缓存只用于即时预览。服务端快照到达前禁止发送，失败则恢复原视图和草稿。
  async function changeSession(target: Switch) {
    if (pending || busy()) return false;
    ui.drawer(false);
    pending = target;
    views.preview(target.path, prefs);
    syncControls();
    syncSidebar();
    try {
      const result = target.branch !== undefined ? await rpc.navigate(target.branch)
        : target.path ? await rpc.resume(target.path) : await rpc.newSession();
      if ("notice" in result && typeof result.notice === "string") ui.notify(result.notice);
      return true;
    } catch (e) {
      if (pending === target) {
        pending = undefined;
        views.preview(views.path, prefs);
        syncControls();
        syncSidebar();
      }
      error((e as Error).message);
      return false;
    }
  }
  function dispatch(action: Action) {
    const prev = state, wasEmpty = views.empty;
    state = reducer(state, action);
    if (state.conn === "unauthorized") { ui.login(); return; }
    const snapshot = action.type === "snapshot";
    const finished = action.type === "events" && action.events.some(e => e.kind === "turn.finished");
    if (snapshot) {
      const path = action.snap.sessionPath;
      const target = pending?.path === path ? pending : undefined;
      pending = undefined;
      const reset = target?.branch !== undefined || (!!target && !path) || (path === views.path && state.t.entries.length < prev.t.entries.length);
      views.snapshot(path, state.t.entries, prefs, reset);
      if (target?.edit !== undefined) box.setText(target.edit);
    } else if (prev.t.entries !== state.t.entries) views.update(state.t.entries, prefs);
    if (prev.info !== state.info && state.info) ui.headerInfo(state.info);
    const model = state.info?.model;
    if (model !== prev.info?.model) {
      contextWindow = 0;
      if (model) rpc.models().then(r => {
        if (state.info?.model !== model) return;
        contextWindow = r.models.find(m => m.current)?.contextWindow ?? 0;
        syncStatus();
      }, () => {});
    }
    const changed = snapshot || prev.info !== state.info || prev.t.running !== state.t.running || prev.compacting !== state.compacting;
    if (changed || finished) syncSidebar(snapshot, finished);
    if (changed || prev.queue !== state.queue || wasEmpty !== views.empty) syncControls();
    else syncStatus();
    if (state.requests[0]?.id !== prev.requests[0]?.id) syncRequest();
  }
  syncControls();
  const disconnect = connectEvents(dispatch);
  return () => {
    disconnect();
    system.removeEventListener("change", apply);
    views.dispose();
    ui.dispose();
    ui.root.remove();
  };
}
