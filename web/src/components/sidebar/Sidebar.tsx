import { useCallback, useEffect, useMemo, useState } from "react";
import { rpc } from "../../api/rpc";
import type { SessionInfo, Tree } from "../../protocol/types";
import { IconBranch, IconChat, IconChevron, IconFolder, IconPanel, IconPencil, IconPlus, IconSearch, IconSettings, IconSprout, IconTrash } from "../icons";
import { groupSessions, shortAge, type SessionGroup } from "./groups";
import styles from "./Sidebar.module.css";

export type SideView = "sessions" | "tree";

interface Props {
  cwd: string; // sprout web 当前的工作目录
  view: SideView;
  onView: (v: SideView) => void;
  // reload 变化时重新拉列表：新快照（切换会话）、一轮结束都会让列表变。
  reload: string;
  busy: boolean;
  onError: (msg: string) => void;
  onInfo: (msg: string) => void;
  onEditPrompt: (text: string) => void;
  onNewSession: () => void;
  onClose: () => void;
  onSettings: () => void;
  onCollapse: () => void;
}

export function Sidebar(p: Props) {
  return (
    <aside className={styles.side}>
      <div className={styles.top}>
        <span className={styles.brand}>
          <span className={styles.brandMark}>
            <IconSprout size={20} />
          </span>
          Sprout
        </span>
        <button type="button" className={styles.close} onClick={() => {
          if (window.matchMedia("(max-width: 860px)").matches) p.onClose();
          else p.onCollapse();
        }} aria-label="收起侧栏"><IconPanel size={19} /></button>
      </div>
      <button type="button" className={styles.newBtn} onClick={p.onNewSession} disabled={p.busy} title="开始新会话（/new）">
        <IconPlus size={18} /> 新会话
      </button>
      <div className={styles.tabs}>
        <button type="button" className={p.view === "sessions" ? styles.tabOn : styles.tab} onClick={() => p.onView("sessions")}>
          <IconChat /> 会话
        </button>
        <button type="button" className={p.view === "tree" ? styles.tabOn : styles.tab} onClick={() => p.onView("tree")}>
          <IconBranch /> 会话树
        </button>
      </div>
      {p.view === "sessions" ? <Sessions {...p} /> : <TreeView {...p} />}
      <div className={styles.footer}>
        <button onClick={p.onSettings}><IconSettings size={18} />设置</button>
      </div>
    </aside>
  );
}

// 各工作目录的展开状态存在 localStorage：每个浏览器自己的偏好。没存过时只展开当前工作目录。
const openKey = "sprout.sidebar.open";

function loadOpen(): Set<string> | null {
  try {
    const v = localStorage.getItem(openKey);
    return v ? new Set(JSON.parse(v) as string[]) : null;
  } catch {
    return null;
  }
}

function saveOpen(open: Set<string>) {
  try {
    localStorage.setItem(openKey, JSON.stringify([...open]));
  } catch {
    // 存不了只影响下次打开
  }
}

function Sessions({ onClose, cwd, reload, busy, onError, onInfo, onNewSession }: Props) {
  const [list, setList] = useState<SessionInfo[]>([]);
  const [q, setQ] = useState("");
  const [editing, setEditing] = useState<string>("");
  const [name, setName] = useState("");
  const [open, setOpen] = useState<Set<string> | null>(loadOpen);

  // 一次取全部目录的会话，在页面里按工作目录分组。
  const load = useCallback(() => {
    rpc.listSessions(true).then((r) => setList(r.sessions), (e) => onError(String(e.message ?? e)));
  }, [onError]);
  useEffect(load, [load, reload]);

  const groups = useMemo(() => {
    const s = q.trim().toLowerCase();
    const all = groupSessions(list, cwd);
    if (!s) return all;
    return all
      .map((g) => ({ ...g, sessions: g.sessions.filter((x) => [x.name, x.prompt, x.id].join("\n").toLowerCase().includes(s)) }))
      .filter((g) => g.sessions.length > 0);
  }, [list, q, cwd]);

  const isOpen = (g: SessionGroup) => (q.trim() ? true : open ? open.has(g.key) : g.current);
  const toggle = (g: SessionGroup) => {
    const next = new Set(open ?? groups.filter((x) => x.current).map((x) => x.key));
    if (next.has(g.key)) next.delete(g.key);
    else next.add(g.key);
    setOpen(next);
    saveOpen(next);
  };

  const resume = (x: SessionInfo) => {
    if (x.current) return onClose();
    rpc.resume(x.path).then((r) => { onInfo(r.notice); onClose(); }, (e) => onError(e.message));
  };
  const rename = (x: SessionInfo) => {
    rpc.rename(x.path, name.trim()).then(
      () => {
        setEditing("");
        load();
      },
      (e) => onError(e.message),
    );
  };
  const remove = (x: SessionInfo) => {
    if (!window.confirm(`删除会话「${x.name || x.prompt || x.id}」？会话文件和它的图片一起删除，不能恢复。`)) return;
    rpc.remove(x.path).then(load, (e) => onError(e.message));
  };

  return (
    <div className={styles.body}>
      <label className={styles.search}><IconSearch /><input placeholder="搜索会话" value={q} onChange={(e) => setQ(e.target.value)} /></label>
      <div className={styles.list}>
        {groups.length === 0 && <div className={styles.empty}>{list.length === 0 ? "还没有会话" : "没有匹配的会话"}</div>}
        {groups.map((g) => (
          <div key={g.key} className={styles.group}>
            <div className={`${styles.groupHead} ${g.current ? styles.groupCurrent : ""}`} title={g.cwd}>
              <button type="button" className={styles.groupToggle} aria-expanded={isOpen(g)} onClick={() => toggle(g)}>
                <span className={`${styles.chevron} ${isOpen(g) ? styles.chevronOpen : ""}`}>
                  <IconChevron size={13} />
                </span>
                <IconFolder size={16} />
                <span className={styles.groupName}>{g.name}</span>
                {g.hint && <span className={styles.groupHint}>{g.hint}</span>}
              </button>
              {g.current ? (
                <button type="button" className={styles.groupAdd} onClick={onNewSession} disabled={busy} title="在这个工作目录开始新会话" aria-label="在这个工作目录开始新会话">
                  <IconPlus size={15} />
                </button>
              ) : (
                <span className={styles.groupCount}>{g.sessions.length}</span>
              )}
            </div>
            {isOpen(g) && g.sessions.length === 0 && <div className={styles.groupEmpty}>还没有会话</div>}
            {isOpen(g) &&
              g.sessions.map((x) => (
                <div key={x.path} className={`${styles.item} ${x.current ? styles.current : ""}`}>
                  {editing === x.path ? (
                    <form
                      className={styles.rename}
                      onSubmit={(e) => {
                        e.preventDefault();
                        rename(x);
                      }}
                    >
                      <input autoFocus value={name} placeholder="名字（留空清除）" onChange={(e) => setName(e.target.value)} />
                      <button type="submit">保存</button>
                      <button type="button" onClick={() => setEditing("")}>
                        取消
                      </button>
                    </form>
                  ) : (
                    <>
                      <button
                        type="button"
                        className={styles.itemMain}
                        onClick={() => resume(x)}
                        disabled={busy && !x.current}
                        title={`${x.prompt}\n${x.turns} 轮 · ${x.model}`}
                      >
                        <span className={styles.itemTitle}>{x.name || x.prompt || "（空会话）"}</span>
                        <span className={styles.itemAge}>{shortAge(x.updated)}</span>
                      </button>
                      <div className={styles.actions}>
                        <button
                          type="button"
                          title="重命名"
                          aria-label="重命名"
                          onClick={() => {
                            setEditing(x.path);
                            setName(x.name);
                          }}
                        >
                          <IconPencil size={14} />
                        </button>
                        {!x.current && (
                          <button type="button" title="删除" aria-label="删除" onClick={() => remove(x)}>
                            <IconTrash size={14} />
                          </button>
                        )}
                      </div>
                    </>
                  )}
                </div>
              ))}
          </div>
        ))}
      </div>
    </div>
  );
}

function TreeView({ onClose, reload, busy, onError, onInfo, onEditPrompt }: Props) {
  const [tree, setTree] = useState<Tree | null>(null);
  const [err, setErr] = useState("");

  useEffect(() => {
    rpc.tree().then(
      (t) => {
        setTree(t);
        setErr("");
      },
      (e) => {
        setTree(null);
        setErr(e.message);
      },
    );
  }, [reload]);

  const depth = useMemo(() => {
    const parent = new Map<number, number>();
    tree?.nodes.forEach((n) => parent.set(n.turn, n.parent));
    const d = new Map<number, number>();
    const get = (t: number): number => {
      if (t === 0) return -1;
      if (d.has(t)) return d.get(t)!;
      const v = get(parent.get(t) ?? 0) + 1;
      d.set(t, v);
      return v;
    };
    tree?.nodes.forEach((n) => get(n.turn));
    return d;
  }, [tree]);

  // 当前位置到根的路径，高亮显示。
  const onPath = useMemo(() => {
    const set = new Set<number>();
    if (!tree) return set;
    const parent = new Map(tree.nodes.map((n) => [n.turn, n.parent]));
    for (let t = tree.current; t > 0; t = parent.get(t) ?? 0) set.add(t);
    return set;
  }, [tree]);

  const go = (turn: number, edit?: string) => {
    rpc.navigate(turn).then(
      (r) => {
        onInfo(r.notice);
        onClose();
        if (edit !== undefined) onEditPrompt(edit);
      },
      (e) => onError(e.message),
    );
  };

  if (err) return <div className={styles.empty}>{err}</div>;
  if (!tree) return <div className={styles.empty}>读取中…</div>;
  return (
    <div className={styles.body}>
      <div className={styles.hint}>所有分支都在同一个会话里，切换后原来的对话随时能切回。</div>
      <div className={styles.list}>
        {tree.nodes.map((n) => (
          <div
            key={n.turn}
            className={`${styles.node} ${onPath.has(n.turn) ? styles.onPath : ""}`}
            style={{ paddingLeft: 8 + Math.min(depth.get(n.turn) ?? 0, 12) * 12 }}
          >
            <div className={styles.nodePrompt} title={n.prompt}>
              {n.turn}. {n.prompt || "（图片）"}
              {n.turn === tree.current && <span className={styles.here}> ← 当前</span>}
            </div>
            {n.reply && <div className={styles.nodeReply}>{n.reply}</div>}
            <div className={styles.nodeActions}>
              <button type="button" disabled={busy || n.turn === tree.current} onClick={() => go(n.turn)}>
                从这里继续
              </button>
              <button type="button" disabled={busy} onClick={() => go(n.parent, n.prompt)}>
                改问这一轮
              </button>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
