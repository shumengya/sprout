import { useCallback, useEffect, useReducer, useRef, useState } from "react";
import { connectEvents } from "./api/events";
import { RpcError, rpc } from "./api/rpc";
import { Composer, type Attachment } from "./components/composer/Composer";
import { parseSlash } from "./components/composer/commands";
import { RequestDialog } from "./components/dialogs/RequestDialog";
import { Settings, type SettingsPage } from "./components/dialogs/Settings";
import { IconFolder, IconInfo, IconMoon, IconPanel, IconSettings, IconSun, Seedling } from "./components/icons";
import { baseName } from "./components/sidebar/groups";
import { Sidebar, type SideView } from "./components/sidebar/Sidebar";
import { StatusBar } from "./components/status/StatusBar";
import { Transcript } from "./components/transcript/Transcript";
import { fmtTokens } from "./lib/format";
import { rememberPreviews } from "./lib/previews";
import { usePreferences } from "./lib/preferences";
import { useTheme } from "./lib/theme";
import { CodeBusy } from "./protocol/types";
import { initialState, reducer } from "./state/app";
import { busyLabel } from "./state/transcript";
import styles from "./App.module.css";

interface Toast {
  text: string;
  tone: "info" | "error";
}

export function App() {
  const [s, dispatch] = useReducer(reducer, initialState);
  const [draft, setDraft] = useState("");
  const [toast, setToast] = useState<Toast | null>(null);
  const [settings, setSettings] = useState<SettingsPage | null>(null);
  const { prefs, update } = usePreferences();
  const { theme, changeTheme, toggleTheme } = useTheme();
  const [side, setSide] = useState<SideView>("sessions");
  const [drawer, setDrawer] = useState(false);
  const [ctxWindow, setCtxWindow] = useState(0);
  const toastTimer = useRef(0);

  useEffect(() => connectEvents(dispatch), []);

  const show = useCallback((text: string, tone: Toast["tone"]) => {
    if (!text) return;
    window.clearTimeout(toastTimer.current);
    setToast({ text, tone });
    toastTimer.current = window.setTimeout(() => setToast(null), tone === "error" ? 6000 : 3500);
  }, []);
  const onError = useCallback((m: string) => show(m, "error"), [show]);
  const onInfo = useCallback((m: string) => show(m, "info"), [show]);

  // 上下文窗口只在模型列表里有：模型换了就重新取一次，状态栏据此算占用百分比。
  const model = s.info?.model ?? "";
  useEffect(() => {
    if (!model) return;
    let active = true;
    rpc.models().then(
      (r) => { if (active) setCtxWindow(r.models.find((m) => m.current)?.contextWindow ?? 0); },
      () => { if (active) setCtxWindow(0); },
    );
    return () => { active = false; };
  }, [model]);

  useEffect(() => {
    const cwd = s.info?.cwd ?? "";
    const base = baseName(cwd);
    document.title = base ? `${base} · Sprout` : "Sprout";
  }, [s.info?.cwd]);

  const running = s.t.running;
  const busy = running || s.compacting;
  const label = busyLabel(s.t, s.compacting);

  const runSlash = async (name: string, args: string) => {
    switch (name) {
      case "new":
        await rpc.newSession();
        return;
      case "compact": {
        const words = args.split(/\s+/).filter(Boolean);
        const keepLast = words[0] === "-k" || words[0] === "--keep-last";
        const focus = (keepLast ? words.slice(1) : words).join(" ");
        dispatch({ type: "compacting", on: true });
        try {
          const r = await rpc.compact(focus, keepLast);
          onInfo(`已压缩：约 ${fmtTokens(r.tokensBefore)} → ${fmtTokens(r.tokensAfter)} token`);
        } finally {
          dispatch({ type: "compacting", on: false });
        }
        return;
      }
      case "model":
      case "effort":
        setSettings("model");
        return;
      case "settings":
        setSettings("appearance");
        return;
      case "tree":
      case "sessions":
        setSide(name === "tree" ? "tree" : "sessions");
        openSidebar();
        return;
      case "theme":
        toggleTheme();
        return;
    }
  };

  const submit = async (text: string, images: Attachment[]): Promise<boolean> => {
    try {
      const slash = images.length === 0 ? parseSlash(text) : null;
      if (slash) {
        await runSlash(slash.name, slash.args);
        return true;
      }
      // 预览要先记下：这一轮的 turn.started 可能比 HTTP 响应先到。
      rememberPreviews(text, images.map((a) => a.url));
      const params = { text, images: images.map(({ data, name }) => ({ data, name })) };
      if (busy) {
        await rpc.queueTurn(params);
      } else {
        try {
          await rpc.startTurn(params);
        } catch (err) {
          // 别的标签页刚好开始了一轮：改成排队，不让用户重发。
          if (err instanceof RpcError && err.code === CodeBusy) await rpc.queueTurn(params);
          else throw err;
        }
      }
      return true;
    } catch (err) {
      onError(err instanceof Error ? err.message : String(err));
      return false;
    }
  };

  if (s.conn === "unauthorized") {
    return (
      <div className={styles.gate}>
        <h1>需要登录</h1>
        <p>请用启动 <code>sprout web</code> 时终端里打印的地址打开（地址里带着登录令牌）。</p>
        <p>重启 sprout web 后令牌会变，旧页面需要用新地址重新打开。</p>
      </div>
    );
  }

  const disabled = s.info && !s.info.available ? s.info.disabled || "当前不能对话" : "";
  const empty = s.t.entries.length === 0;
  const notices = s.info?.notices ?? [];
  const showSettings = () => {
    setDrawer(false);
    setSettings("appearance");
  };
  const openSidebar = () => {
    if (window.matchMedia("(max-width: 860px)").matches) setDrawer(true);
    else update({ collapsed: false });
  };

  return (
    <div className={`${styles.app} ${prefs.collapsed ? styles.collapsed : ""} ${prefs.wide ? styles.wide : ""}`}>
      <div className={`${styles.sideWrap} ${drawer ? styles.drawerOpen : ""}`}>
        <Sidebar
          cwd={s.info?.cwd ?? ""}
          view={side}
          onView={setSide}
          reload={`${s.version}:${running}`}
          busy={busy}
          onError={onError}
          onInfo={onInfo}
          onEditPrompt={setDraft}
          onNewSession={() => {
            rpc.newSession().catch((e) => onError(e.message));
            setDrawer(false);
          }}
          onClose={() => setDrawer(false)}
          onCollapse={() => update({ collapsed: true })}
          onSettings={showSettings}
        />
      </div>
      {drawer && <div className={styles.scrim} onClick={() => setDrawer(false)} />}
      <main className={styles.main}>
        <header className={styles.header}>
          <button className={styles.menu} onClick={openSidebar} aria-label="打开侧栏"><IconPanel size={19} /></button>
          <button className={styles.cwd} onClick={() => setSettings("workspace")} title={s.info?.cwd}>
            <IconFolder size={17} /><span>{baseName(s.info?.cwd ?? "") || "工作区"}</span>
          </button>
          {notices.length > 0 && (
            <button className={styles.notices} onClick={() => setSettings("workspace")} title={notices.join("\n")} aria-label={`${notices.length} 条启动提示`}>
              <IconInfo />{notices.length}
            </button>
          )}
          <button onClick={toggleTheme} title="切换浅色 / 深色（/theme）" aria-label="切换浅色 / 深色">
            <span className={styles.sun}><IconSun size={18} /></span>
            <span className={styles.moon}><IconMoon size={18} /></span>
          </button>
          <button className={styles.menu} onClick={showSettings} title="设置" aria-label="设置"><IconSettings size={19} /></button>
        </header>
        {disabled && <div className={styles.banner}>{disabled}</div>}
        {!empty && <Transcript t={s.t} prefs={prefs} />}
        <div className={empty ? styles.landing : styles.dock}>
          {empty && <div className={styles.welcome}><Seedling /><h1>今天想做点什么？</h1></div>}
          <Composer
            value={draft}
            onChange={setDraft}
            running={busy}
            disabled={disabled}
            queue={s.queue}
            empty={empty}
            modifierEnter={prefs.modifierEnter}
            info={s.info}
            onModel={() => setSettings("model")}
            onSubmit={submit}
            onCancel={() => rpc.cancel().catch((e) => onError(e.message))}
            onUnqueue={() => rpc.unqueue().catch((e) => onError(e.message))}
          />
          <StatusBar conn={s.conn} label={label} usage={s.t.usage} ctxTokens={s.t.ctxTokens}
            ctxWindow={ctxWindow} speed={s.t.speed} showUsage={prefs.showUsage && !empty} />
        </div>
      </main>
      {settings && !s.requests.length && <Settings page={settings} onPage={setSettings} onClose={() => setSettings(null)}
        prefs={prefs} update={update} theme={theme} changeTheme={changeTheme} info={s.info} busy={busy} />}
      {s.requests[0] && <RequestDialog key={s.requests[0].id} req={s.requests[0]} onError={onError} />}
      {toast && <div role="status" className={`${styles.toast} ${toast.tone === "error" ? styles.toastError : ""}`}>{toast.text}</div>}
    </div>
  );
}
