import { memo, useEffect, useState } from "react";
import { rpc } from "../../api/rpc";
import type { WireImage } from "../../protocol/types";
import { diffRows, fmtBytes, fmtSeconds, fmtTokens, grepPreview, outputLines, toolStatus, type DiffRow, type Tone } from "../../lib/format";
import { previewsFor } from "../../lib/previews";
import type { Entry, SubRun } from "../../state/transcript";
import { IconCheck, IconChevron, IconCopy, IconSprout } from "../icons";
import { Markdown } from "./Markdown";
import styles from "./Transcript.module.css";

const toneClass: Record<Tone, string> = {
  normal: "",
  ok: styles.ok,
  faint: styles.faint,
  warn: styles.warn,
  error: styles.error,
};

// 工具卡片折叠时最多显示的输出行数；子代理运行中最多列出的最近几次调用。与 TUI 相同。
const previewMax = 8;
const subPreview = 4;
// 改动卡片收起时最多显示的 diff 行数，与 TUI 的 diffPreviewMax 相同。
const diffPreviewMax = 16;

export const EntryView = memo(function EntryView({ entry, expandThinking, previewTools }: { entry: Entry; expandThinking: boolean; previewTools: boolean }) {
  switch (entry.kind) {
    case "user":
      return <UserMessage text={entry.text} images={entry.images} />;
    case "assistant":
      return (
        <div className={styles.assistant}>
          <div className={styles.author}>
            <IconSprout size={20} /> Sprout
            {!entry.streaming && <CopyAnswer text={entry.text} />}
          </div>
          <Markdown text={entry.text} />
          {entry.streaming && <span className={styles.cursor} />}
        </div>
      );
    case "thinking":
      return <Thinking key={String(expandThinking)} entry={entry} expanded={expandThinking} />;
    case "tool":
      return <ToolCard entry={entry} previewTools={previewTools} />;
    case "notice":
      return <div className={styles.notice}>{entry.text}</div>;
    case "warn":
      return <div className={`${styles.notice} ${styles.warn}`}>⟳ {entry.text}</div>;
    case "error":
      return <div className={`${styles.notice} ${styles.error}`}>✗ 错误：{entry.text}</div>;
    case "stats":
      return <div className={styles.stats}>{entry.text}</div>;
  }
});

function CopyAnswer({ text }: { text: string }) {
  const [status, setStatus] = useState("");
  useEffect(() => {
    if (!status) return;
    const timer = window.setTimeout(() => setStatus(""), 1800);
    return () => window.clearTimeout(timer);
  }, [status]);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setStatus("已复制");
    } catch {
      setStatus("复制失败");
    }
  };
  return <button onClick={copy} aria-label={status || "复制回答"} title="复制回答" aria-live="polite">
    {status === "已复制" ? <IconCheck /> : <IconCopy />}{status}
  </button>;
}

function UserMessage({ text, images }: { text: string; images: WireImage[] }) {
  const local = previewsFor(text);
  return (
    <div className={styles.user}>
      {images.length > 0 && (
        <div className={styles.images}>
          {images.map((img, i) => {
            const src = img.path ? `/api/files/${img.path.split("/").map(encodeURIComponent).join("/")}` : local[i];
            return src ? (
              <a key={i} href={src} target="_blank" rel="noopener noreferrer" className={styles.thumb}>
                <img src={src} alt={img.name} />
              </a>
            ) : (
              <span key={i} className={styles.imageChip}>
                [{img.name}] {img.bytes > 0 && fmtBytes(img.bytes)}
              </span>
            );
          })}
        </div>
      )}
      {text && <div className={styles.userText}>{text}</div>}
    </div>
  );
}

function Thinking({ entry, expanded }: { expanded: boolean; entry: Extract<Entry, { kind: "thinking" }> }) {
  const [open, setOpen] = useState(expanded);
  const parts = ["思考"];
  if (entry.streaming) parts[0] = "思考中…";
  if (entry.durationMs) parts.push(fmtSeconds(entry.durationMs));
  if (entry.tokens) parts.push(`${fmtTokens(entry.tokens)} token`);
  else if (entry.est) parts.push(`约 ${fmtTokens(entry.est)} token`);
  const lines = entry.text.trimEnd().split("\n");
  return (
    <div className={styles.thinking}>
      <button type="button" className={styles.thinkHead} aria-expanded={open || entry.streaming} onClick={() => setOpen(!open)} disabled={entry.streaming}>
        <IconChevron size={14} /> {parts.join(" · ")}
      </button>
      {entry.streaming && <div className={styles.thinkBody}>{lines.slice(-4).join("\n")}</div>}
      {!entry.streaming && open && <div className={styles.thinkBody}>{entry.text}</div>}
    </div>
  );
}

function ToolCard({ entry, previewTools }: { previewTools: boolean; entry: Extract<Entry, { kind: "tool" }> }) {
  const [open, setOpen] = useState(false);
  const r = entry.result;
  let status: { label: string; detail: string; tone: Tone };
  if (entry.status === "running") status = { label: "运行中…", detail: "", tone: "faint" };
  else if (entry.status === "background") status = { label: "后台运行中…", detail: "", tone: "faint" };
  else status = r ? toolStatus(r) : { label: "", detail: "", tone: "faint" };
  const lines = r && entry.status === "done" && !r.change ? outputLines(r) : [];
  const preview = lines.slice(0, previewTools ? previewMax : 0);
  const shown = open ? lines : entry.name === "grep" ? preview.map(grepPreview) : preview;
  const shortened = !open && shown.some((line, i) => line !== lines[i]);
  // edit、write 改了文件：输出只是一句“已修改”，换成显示改动本身。
  const change = r && entry.status === "done" ? r.change : undefined;
  const rows = change ? diffRows(change) : [];
  const shownRows = open ? rows : rows.slice(0, previewTools ? diffPreviewMax : 0);
  const foldable = entry.status !== "running";
  const command = entry.command.replaceAll("\n", " ");
  const remaining = change ? rows.length - shownRows.length : lines.length - shown.length;
  return (
    <div className={styles.tool}>
      <div className={styles.toolHeader}>
        <button type="button" className={styles.toolHead} aria-expanded={open} disabled={!foldable} onClick={() => setOpen(!open)} title={entry.command}>
          <IconChevron size={14} />
          <span className={styles.toolName}>{entry.name}</span>
          <span className={styles.toolArgs}>{open ? entry.command : command}</span>
        </button>
        <div className={styles.toolStatus}>
          <span className={toneClass[status.tone]}>{status.label}</span>
          {change && (
            <>
              <span className={styles.diffAdd}>+{change.added}</span>
              {(!change.created || change.removed > 0) && <span className={styles.diffDel}>−{change.removed}</span>}
            </>
          )}
        </div>
      </div>
      {entry.name === "agent" && entry.status !== "done" && <TaskControls id={entry.id} background={entry.status === "background"} />}
      {entry.sub && <Subagent sub={entry.sub} open={open} />}
      {shown.length > 0 && <pre className={styles.output}>{shown.join("\n")}</pre>}
      {shownRows.length > 0 && <DiffView rows={shownRows} />}
      {(remaining > 0 || shortened || status.detail) && (
        <div className={styles.toolFooter}>
          {(remaining > 0 || shortened) && (
            <button type="button" className={styles.more} onClick={() => setOpen(true)}>
              {remaining > 0 ? `展开剩余 ${remaining} 行` : "查看原文"}
            </button>
          )}
          {status.detail && <span>{status.detail}</span>}
        </div>
      )}
      {change?.truncated && rows.length === shownRows.length && <div className={styles.faint}>… 改动较多，后面的没有记录</div>}
    </div>
  );
}

// DiffView 是改动片段：行号、符号、内容，新增绿色、删除红色、上下文淡色，片段之间用 ⋯ 隔开。
function DiffView({ rows }: { rows: DiffRow[] }) {
  const width = String(Math.max(...rows.map((r) => r.no))).length;
  return (
    <pre className={styles.output}>
      {rows.map((r, i) => {
        if (r.op === "gap") {
          return <div key={i} className={styles.faint}>{" ".repeat(width)} ⋯</div>;
        }
        const cls = r.op === "+" ? styles.diffAdd : r.op === "-" ? styles.diffDel : styles.faint;
        return (
          <div key={i}>
            <span className={styles.faint}>{String(r.no).padStart(width)}</span> <span className={cls}>{r.op} {r.text}</span>
          </div>
        );
      })}
    </pre>
  );
}

function TaskControls({ id, background }: { id: string; background: boolean }) {
  const [text, setText] = useState("");
  const [pending, setPending] = useState(false);
  const [notice, setNotice] = useState("");
  async function submit(cancel: boolean) {
    setPending(true);
    try {
      if (cancel) await rpc.cancelSubagent(id);
      else {
        await rpc.sendSubagent(id, text.trim());
        setText("");
      }
      setNotice(cancel ? "已请求取消" : "补充消息已排队");
    } catch (err) {
      setNotice(err instanceof Error ? err.message : String(err));
    } finally {
      setPending(false);
    }
  }
  return (
    <form className={styles.taskControls} onSubmit={(e) => { e.preventDefault(); void submit(false); }}>
      <input aria-label="补充子代理任务" placeholder="给这个子代理补充任务" disabled={pending} value={text} onChange={(e) => setText(e.target.value)} />
      <button disabled={pending || !text.trim()}>发送</button>
      {background && <button type="button" disabled={pending} onClick={() => void submit(true)}>取消此任务</button>}
      <span role="status" className={styles.faint}>{notice}</span>
    </form>
  );
}

function Subagent({ sub, open }: { sub: SubRun; open: boolean }) {
  let head = `子代理 ${sub.agent} · ${sub.steps.length} 次工具调用`;
  if (sub.output > 0) head += ` · 输出 ${fmtTokens(sub.output)} token`;
  const hidden = !open && sub.steps.length > subPreview ? sub.steps.length - subPreview : 0;
  const steps = hidden > 0 ? sub.steps.slice(-subPreview) : sub.steps;
  return (
    <div className={styles.sub}>
      <div className={styles.faint}>{head}</div>
      {hidden > 0 && <div className={styles.faint}>… 前面还有 {hidden} 次</div>}
      {steps.map((s) => {
        let mark = <span className={styles.faint}>✓</span>;
        if (s.running) mark = <span className={styles.warn}>▸</span>;
        else if (s.result?.cancelled) mark = <span className={styles.warn}>-</span>;
        else if (s.result && (s.result.error || s.result.exitCode !== 0 || s.result.timedOut)) mark = <span className={styles.error}>✗</span>;
        return (
          <div key={s.id} className={styles.subStep}>
            {mark} {s.name}({s.command.split(/\s+/).join(" ")})
          </div>
        );
      })}
      {sub.error && <div className={styles.error}>子代理出错：{sub.error.split("\n")[0]}</div>}
    </div>
  );
}
