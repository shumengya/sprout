import { useEffect, useRef, useState } from "react";
import { rpc } from "../../api/rpc";
import { fmtTokens } from "../../lib/format";
import type { EffortList, Info, ModelInfo } from "../../protocol/types";
import type { Conn } from "../../state/app";
import type { Usage } from "../../state/transcript";
import styles from "./StatusBar.module.css";

export type Panel = "" | "model" | "effort";

interface Props {
  info: Info | null;
  conn: Conn;
  label: string; // 正在做的事，空串表示空闲
  usage: Usage;
  ctxTokens: number;
  ctxWindow: number;
  speed: number;
  panel: Panel;
  onPanel: (p: Panel) => void;
  busy: boolean;
  onError: (msg: string) => void;
  onInfo: (msg: string) => void;
}

const connText: Record<Conn, string> = {
  connecting: "连接中…",
  open: "",
  reconnecting: "连接断开，正在重连…",
  unauthorized: "未登录",
};

export function StatusBar(p: Props) {
  const cache = p.usage.cacheRead + p.usage.cacheWrite;
  const pct = p.ctxWindow > 0 && p.ctxTokens > 0 ? Math.round((p.ctxTokens / p.ctxWindow) * 100) : -1;
  return (
    <div className={styles.bar}>
      <span className={styles.state}>
        {connText[p.conn] ? (
          <span className={styles.warn}>{connText[p.conn]}</span>
        ) : p.label ? (
          <>
            <span className={styles.spinner} />
            {p.label}
          </>
        ) : (
          <span className={styles.idle}>空闲</span>
        )}
      </span>
      <span className={styles.metrics}>
        <span title="输入（未命中缓存）">输入 {fmtTokens(p.usage.input)}</span>
        <span title="输出">输出 {fmtTokens(p.usage.output)}</span>
        {cache > 0 && <span title="缓存读 / 写">缓存 {fmtTokens(p.usage.cacheRead)}/{fmtTokens(p.usage.cacheWrite)}</span>}
        {p.ctxTokens > 0 && (
          <span title="上下文占用（最近一次请求的输入）">
            上下文 {fmtTokens(p.ctxTokens)}
            {pct >= 0 && ` (${pct}%)`}
          </span>
        )}
        {p.speed > 0 && <span title="最近一次调用的输出速度">{p.speed.toFixed(1)} token/s</span>}
      </span>
      <span className={styles.pickers}>
        <span className={styles.anchor}>
          <button type="button" className={styles.pill} onClick={() => p.onPanel(p.panel === "model" ? "" : "model")} title="切换模型（/model）">
            {p.info?.model || "模型"}
          </button>
          {p.panel === "model" && <ModelPicker {...p} />}
        </span>
        <span className={styles.anchor}>
          <button type="button" className={styles.pill} onClick={() => p.onPanel(p.panel === "effort" ? "" : "effort")} title="思考程度（/effort）">
            思考 {p.info?.effort || "—"}
          </button>
          {p.panel === "effort" && <EffortPicker {...p} />}
        </span>
      </span>
    </div>
  );
}

// useOutside 在点到面板外面或按 Esc 时关闭它。
function useOutside(close: () => void) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.parentElement?.contains(e.target as Node)) close();
    };
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && close();
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [close]);
  return ref;
}

function ModelPicker({ onPanel, onError, onInfo, busy }: Props) {
  const [models, setModels] = useState<ModelInfo[] | null>(null);
  const [q, setQ] = useState("");
  const ref = useOutside(() => onPanel(""));
  useEffect(() => {
    rpc.models().then((r) => setModels(r.models), (e) => onError(e.message));
  }, [onError]);
  const shown = (models ?? []).filter((m) => m.ref.toLowerCase().includes(q.trim().toLowerCase()));
  const pick = (m: ModelInfo) => {
    rpc.switchModel(m.ref).then(
      (r) => {
        onInfo(r.notice);
        onPanel("");
      },
      (e) => onError(e.message),
    );
  };
  return (
    <div ref={ref} className={styles.panel}>
      <input className={styles.filter} autoFocus placeholder="搜索模型" value={q} onChange={(e) => setQ(e.target.value)} />
      {busy && <div className={styles.note}>正在进行的这一轮结束后才能切换模型</div>}
      <div className={styles.options}>
        {models === null && <div className={styles.note}>读取中…</div>}
        {shown.map((m) => (
          <button type="button" key={m.ref} className={`${styles.option} ${m.current ? styles.on : ""}`} disabled={busy} onClick={() => pick(m)}>
            <span>{m.ref}</span>
            <span className={styles.optDetail}>
              {m.contextWindow > 0 && `${fmtTokens(m.contextWindow)} 上下文`}
              {m.vision && " · 识图"}
              {!m.tools && " · 无工具"}
            </span>
          </button>
        ))}
      </div>
    </div>
  );
}

function EffortPicker({ onPanel, onError, onInfo }: Props) {
  const [list, setList] = useState<EffortList | null>(null);
  const ref = useOutside(() => onPanel(""));
  useEffect(() => {
    rpc.efforts().then(setList, (e) => onError(e.message));
  }, [onError]);
  const pick = (name: string) => {
    rpc.setEffort(name).then(
      (r) => {
        onInfo(r.notice);
        onPanel("");
      },
      (e) => onError(e.message),
    );
  };
  return (
    <div ref={ref} className={styles.panel}>
      {list === null && <div className={styles.note}>读取中…</div>}
      {list?.unsupported && <div className={styles.note}>{list.unsupported}</div>}
      <div className={styles.options}>
        {list?.levels.map((l) => (
          <button type="button" key={l.name} className={`${styles.option} ${l.name === list.current ? styles.on : ""}`} onClick={() => pick(l.name)}>
            <span>{l.name}</span>
            <span className={styles.optDetail}>{l.detail}</span>
          </button>
        ))}
      </div>
      <div className={styles.note}>一轮进行中也能调，从下一次请求模型起生效。</div>
    </div>
  );
}
