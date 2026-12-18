import { connectEvents } from "./api/events";
import { rpc } from "./api/rpc";
import { composer } from "./components/composer/Composer";
import { submitter } from "./components/composer/submit";
import { taskDialogs } from "./components/dialogs/Tasks";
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
  title?: string;
  branch?: number;
  edit?: string;
}

export function mountApp(host: HTMLElement) {
  let state = initialState;
  let prefs = readPreferences(), theme = readTheme();
  let pending: Switch | undefined;
  let selected: Switch | undefined;
  let contextWindow = 0, settingsOpen = false;
  let request: HTMLElement | undefined;
  const busy = () => state.t.running || state.compacting;
  const system = matchMedia("(prefers-color-scheme: dark)");
  const apply = () => applyTheme(theme);
  system.addEventListener("change", apply);
  apply();

  const ui = shell({ cron: () => tasks.cron("").catch(e => error(e.message)), open: openSidebar, settings: () => openSettings("appearance"), workspace: () => openSettings("workspace"), theme: toggleTheme });
  const error = (message: string) => ui.notify(message, true);
  const tasks = taskDialogs(ui.root, ui.notify);
  const dialog = settings({ close() { dialog.hide(); settingsOpen = false; }, update: configure, changeTheme });
  const status = statusBar();
  const create = () => changeSession({ path: "" });
  const side = sidebar({
    create, resume: (path, title) => changeSession({ path, title }),
    navigate: (branch, edit) => changeSession({ path: views.path, branch, edit }),
    current(path) { views.bind(path); syncSidebar(); },
    forget: path => views.forget(path), close: () => ui.drawer(false), collapse: () => configure({ collapsed: true }),
    settings: () => openSettings("appearance"), error,
  });
  const box = composer({
    workflow: (kind, args) => tasks.workflow(kind, args).catch(e => error(e.message)),
    submit: submitter({ ...tasks, busy, create, compacting: on => dispatch({ type: "compacting", on }), settings: openSettings,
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
      tasks.close();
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
    ui.main.ariaBusy = String(!!pending);
    const loading = views.empty ? selected?.title : undefined;
    const empty = views.empty && !loading;
    ui.layout(prefs.collapsed, prefs.wide, empty, loading);
    box.update(state.info, busy(), empty, prefs.modifierEnter, state.queue, !!pending, selected?.edit !== undefined);
    dialog.sync(prefs, theme, state.info, busy() || !!pending);
    syncStatus();
  }
  function syncSidebar(snapshot = false, finished = false) {
    if (state.info) side.update(state.info.cwd, selected?.path ?? views.path, busy(), snapshot, finished, !!pending);
  }

  // 预览和编辑跟随最后一次点击；改变服务端会话的请求串行发出，只有快照能解锁发送。
  async function changeSession(target: Switch) {
    if (busy() || (pending && target.branch !== undefined)) return false;
    ui.drawer(false);
    const active = pending;
    pending ??= target;
    selected = target;
    views.preview(target.path, prefs, !target.path && target.branch === undefined);
    syncControls();
    syncSidebar();
    if (active) return true;
    return requestSwitch(target);
  }
  function advance(path: string) {
    if (selected && selected.path !== pending?.path && selected.path !== path) {
      pending = selected;
      void requestSwitch(pending);
    } else {
      pending = selected = undefined;
    }
  }
  async function requestSwitch(target: Switch): Promise<boolean> {
    try {
      const result = target.branch !== undefined ? await rpc.navigate(target.branch)
        : target.path ? await rpc.resume(target.path) : await rpc.newSession();
      if ((selected?.path ?? views.path) === target.path && "notice" in result && typeof result.notice === "string"
        && (!result.notice.startsWith("已恢复会话") || result.notice.includes("；"))) ui.notify(result.notice);
      return true;
    } catch (e) {
      if (pending === target) {
        advance(views.path);
        if (!pending) views.preview(views.path, prefs);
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
      if (target) advance(path);
      const reset = target?.branch !== undefined || (!!target && !path) || (path === views.path && state.t.entries.length < prev.t.entries.length);
      views.snapshot(path, state.t.entries, prefs, reset, !pending);
      if (!pending && target?.edit !== undefined) box.setText(target.edit);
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
