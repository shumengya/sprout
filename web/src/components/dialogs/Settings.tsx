import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { rpc } from "../../api/rpc";
import { fmtTokens } from "../../lib/format";
import type { Preferences } from "../../lib/preferences";
import type { Theme } from "../../lib/theme";
import type { EffortList, Info, ModelInfo } from "../../protocol/types";
import { IconChat, IconCheck, IconClose, IconFolder, IconModel, IconSearch, IconSun } from "../icons";
import styles from "./Settings.module.css";

const pages = {
  appearance: { title: "外观", Icon: IconSun },
  chat: { title: "对话", Icon: IconChat },
  model: { title: "模型", Icon: IconModel },
  workspace: { title: "工作区", Icon: IconFolder },
};
export type SettingsPage = keyof typeof pages;
const themes = { system: "跟随系统", light: "浅色", dark: "深色" };

interface Props {
  page: SettingsPage;
  onPage: (page: SettingsPage) => void;
  onClose: () => void;
  prefs: Preferences;
  update: (patch: Partial<Preferences>) => void;
  theme: Theme;
  changeTheme: (theme: Theme) => void;
  info: Info | null;
  busy: boolean;
}

export function Settings({ page, onPage, onClose, prefs, update, theme, changeTheme, info, busy }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const el = dialog.current!;
    el.showModal();
    el.querySelector<HTMLButtonElement>('[aria-current="page"]')?.focus();
    return () => el.close();
  }, []);

  return (
    <dialog ref={dialog} className={styles.dialog} aria-labelledby="settings-title" onCancel={onClose}
      onClick={(e) => { if (e.target === e.currentTarget) onClose(); }}>
      <div className={styles.layout}>
        <nav className={styles.nav} aria-label="设置分类">
          <h2 id="settings-title">设置</h2>
          {(Object.keys(pages) as SettingsPage[]).map((key) => {
            const { Icon, title } = pages[key];
            return <button key={key} aria-current={page === key ? "page" : undefined} onClick={() => onPage(key)}><Icon size={18} />{title}</button>;
          })}
        </nav>
        <button className={styles.close} onClick={onClose} aria-label="关闭设置"><IconClose size={20} /></button>
        <section key={page} className={styles.content} aria-label={pages[page].title}>
          <h2>{pages[page].title}</h2>
          {page === "appearance" && <>
            <h3>主题</h3>
            <div className={styles.themes}>
              {(Object.keys(themes) as Theme[]).map((t) => (
                <button key={t} aria-pressed={theme === t} onClick={() => changeTheme(t)}>
                  <span className={styles.preview} data-preview={t} aria-hidden="true"><i /><i /></span>
                  {themes[t]}{theme === t && <IconCheck />}
                </button>
              ))}
            </div>
            <div className={styles.row}>
              <span>对话字号</span>
              <div className={styles.segment}>{[14, 16, 18].map((fontSize) => (
                <button key={fontSize} aria-pressed={prefs.fontSize === fontSize} onClick={() => update({ fontSize })}>{fontSize}</button>
              ))}</div>
            </div>
            <Switch label="宽屏阅读" hint="加宽对话正文和输入框" checked={prefs.wide} onChange={(wide) => update({ wide })} />
            <div className={styles.sample} style={{ fontSize: prefs.fontSize }}>你好，我是 Sprout。<code>console.log("Hello")</code></div>
          </>}
          {page === "chat" && <>
            <label className={styles.row}>发送快捷键
              <select value={prefs.modifierEnter ? "modifier" : "enter"} onChange={(e) => update({ modifierEnter: e.target.value === "modifier" })}>
                <option value="enter">Enter</option><option value="modifier">Ctrl / ⌘ + Enter</option>
              </select>
            </label>
            <Switch label="展开思考内容" hint="思考结束后默认显示全文" checked={prefs.expandThinking} onChange={(expandThinking) => update({ expandThinking })} />
            <Switch label="预览工具结果" hint="收起时显示部分输出和文件改动" checked={prefs.previewTools} onChange={(previewTools) => update({ previewTools })} />
            <Switch label="显示用量" hint="在输入框下方显示 Token、上下文占用和速度" checked={prefs.showUsage} onChange={(showUsage) => update({ showUsage })} />
          </>}
          {(page === "chat" || page === "appearance") && <p className={styles.note}>这些偏好只保存在当前浏览器。</p>}
          {page === "model" && <Models info={info} busy={busy} />}
          {page === "workspace" && (info ? <>
            {info.notices.length > 0 && <div className={styles.notices}><strong>启动提示</strong>{info.notices.map((n, i) => <div key={i}>{n}</div>)}</div>}
            <dl>
              <dt>工作目录</dt><dd>{info.cwd}</dd>
              <dt>数据目录</dt><dd>{info.dataDir}</dd>
              <dt>当前模型</dt><dd>{info.model}</dd>
              <dt>Sprout 版本</dt><dd>{info.version}</dd>
            </dl>
            <h3>可用工具 · {info.tools.length}</h3>
            <div className={styles.tools}>{info.tools.map((name) => <code key={name}>{name}</code>)}</div>
          </> : <p>连接中…</p>)}
        </section>
      </div>
    </dialog>
  );
}

function Switch({ label, hint, checked, onChange }: { label: string; hint: string; checked: boolean; onChange: (v: boolean) => void }) {
  return (
    <label className={styles.row}>
      <span>{label}<small>{hint}</small></span>
      <input type="checkbox" role="switch" aria-label={label} checked={checked} onChange={(e) => onChange(e.target.checked)} />
    </label>
  );
}

function Models({ info, busy }: { info: Info | null; busy: boolean }) {
  const [models, setModels] = useState<ModelInfo[]>();
  const [effort, setEffort] = useState<EffortList>();
  const [query, setQuery] = useState("");
  const [pending, setPending] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    let active = true;
    setEffort(undefined);
    setModels(undefined);
    const fail = (e: Error) => { if (active) setError(e.message); };
    rpc.models().then((r) => { if (active) setModels(r.models); }, fail);
    rpc.efforts().then((r) => { if (active) setEffort(r); }, fail);
    return () => { active = false; };
  }, [info?.model]);

  const change = async (request: Promise<{ notice: string }>) => {
    setPending(true);
    setNotice("");
    setError("");
    try {
      const result = await request;
      setNotice(result.notice);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setPending(false);
    }
  };
  const shown = models?.filter((m) => m.ref.toLowerCase().includes(query.trim().toLowerCase()));
  return <>
    <p className={styles.note}>更改会保存到 settings.jsonc，并同步到当前服务的所有标签页。</p>
    {error && <div role="alert" className={styles.error}>{error}</div>}
    {notice && <div role="status">{notice}</div>}
    <h3>思考程度</h3>
    {effort?.unsupported ? <p className={styles.note}>{effort.unsupported}</p> : (
      <div className={styles.levels}>
        {effort?.levels.map((level) => <button key={level.name} title={level.detail} disabled={pending}
          aria-pressed={level.name === (info?.effort || effort.current)} onClick={() => change(rpc.setEffort(level.name))}>{level.name}</button>)}
      </div>
    )}
    <h3>切换模型</h3>
    <label className={styles.search}><IconSearch /><input placeholder="搜索模型" value={query} onChange={(e) => setQuery(e.target.value)} /></label>
    {busy && <p className={styles.note}>当前轮次结束后才能切换模型。</p>}
    {!shown && !error && <p>读取中…</p>}
    {shown?.length === 0 && <p className={styles.note}>没有匹配的模型</p>}
    {shown?.map((m) => <button className={styles.model} key={m.ref} disabled={busy || pending} aria-pressed={m.current}
      onClick={() => change(rpc.switchModel(m.ref))}>
      <span>{m.ref}<small>{fmtTokens(m.contextWindow)} 上下文{m.vision && " · 识图"}{!m.tools && " · 无工具"}</small></span>
      {m.current && <IconCheck size={18} />}
    </button>)}
  </>;
}
