import { fmtTokens } from "../../lib/format";
import type { Conn } from "../../state/app";
import type { Usage } from "../../state/transcript";
import styles from "./StatusBar.module.css";

interface Props {
  showUsage: boolean;
  conn: Conn;
  label: string; // 正在做的事，空串表示空闲
  usage: Usage;
  ctxTokens: number;
  ctxWindow: number;
  speed: number;
}

const connText: Record<Conn, string> = {
  connecting: "连接中…",
  open: "",
  reconnecting: "连接断开，正在重连…",
  unauthorized: "未登录",
};

export function StatusBar(p: Props) {
  if (p.conn === "open" && !p.label && !p.showUsage) return null;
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
      {p.showUsage && <span className={styles.metrics}>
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
      </span>}
    </div>
  );
}
