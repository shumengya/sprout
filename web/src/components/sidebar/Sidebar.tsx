import { useCallback, useEffect, useMemo, useState } from "react";
import { rpc } from "../../api/rpc";
import type { SessionInfo, Tree } from "../../protocol/types";
import styles from "./Sidebar.module.css";

export type SideView = "sessions" | "tree";

interface Props {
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
}

export function Sidebar(p: Props) {
  return (
    <aside className={styles.side}>
      <div className={styles.top}>
        <span className={styles.brand}>Sprout</span>
        <button type="button" className={styles.newBtn} onClick={p.onNewSession} disabled={p.busy} title="开始新会话（/new）">
          + 新会话
        </button>
        <button type="button" className={styles.close} onClick={p.onClose} aria-label="收起侧栏">
          ×
        </button>
      </div>
      <div className={styles.tabs}>
        <button type="button" className={p.view === "sessions" ? styles.tabOn : styles.tab} onClick={() => p.onView("sessions")}>
          会话
        </button>
        <button type="button" className={p.view === "tree" ? styles.tabOn : styles.tab} onClick={() => p.onView("tree")}>
          会话树
        </button>
      </div>
      {p.view === "sessions" ? <Sessions {...p} /> : <TreeView {...p} />}
    </aside>
  );
}

function relTime(iso: string): string {
  const d = new Date(iso).getTime();
  if (!d) return "";
  const s = Math.max((Date.now() - d) / 1000, 0);
  if (s < 60) return "刚刚";
  if (s < 3600) return `${Math.floor(s / 60)} 分钟前`;
  if (s < 86400) return `${Math.floor(s / 3600)} 小时前`;
  if (s < 86400 * 30) return `${Math.floor(s / 86400)} 天前`;
  return new Date(iso).toLocaleDateString();
}

function Sessions({ reload, busy, onError, onInfo }: Props) {
  const [list, setList] = useState<SessionInfo[]>([]);
  const [all, setAll] = useState(false);
  const [q, setQ] = useState("");
  const [editing, setEditing] = useState<string>("");
  const [name, setName] = useState("");

  const load = useCallback(() => {
    rpc.listSessions(all).then((r) => setList(r.sessions), (e) => onError(String(e.message ?? e)));
  }, [all, onError]);
  useEffect(load, [load, reload]);

  const shown = useMemo(() => {
    const s = q.trim().toLowerCase();
    if (!s) return list;
    return list.filter((x) => (x.name + "\n" + x.prompt + "\n" + x.id).toLowerCase().includes(s));
  }, [list, q]);

  const resume = (x: SessionInfo) => {
    if (x.current) return;
    rpc.resume(x.path).then((r) => onInfo(r.notice), (e) => onError(e.message));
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
      <input className={styles.search} placeholder="搜索会话" value={q} onChange={(e) => setQ(e.target.value)} />
      <label className={styles.check}>
        <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /> 显示所有目录的会话
      </label>
      <div className={styles.list}>
        {shown.length === 0 && <div className={styles.empty}>{list.length === 0 ? "还没有会话" : "没有匹配的会话"}</div>}
        {shown.map((x) => (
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
                <button type="button" className={styles.itemMain} onClick={() => resume(x)} disabled={busy && !x.current} title={x.prompt}>
                  <span className={styles.itemTitle}>{x.name || x.prompt || "（空会话）"}</span>
                  <span className={styles.itemMeta}>
                    {relTime(x.updated)} · {x.turns} 轮{all && x.cwd ? ` · ${x.cwd}` : ""}
                  </span>
                </button>
                <div className={styles.actions}>
                  <button
                    type="button"
                    title="重命名"
                    onClick={() => {
                      setEditing(x.path);
                      setName(x.name);
                    }}
                  >
                    ✎
                  </button>
                  {!x.current && (
                    <button type="button" title="删除" onClick={() => remove(x)}>
                      🗑
                    </button>
                  )}
                </div>
              </>
            )}
          </div>
        ))}
      </div>
    </div>
  );
}

function TreeView({ reload, busy, onError, onInfo, onEditPrompt }: Props) {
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
