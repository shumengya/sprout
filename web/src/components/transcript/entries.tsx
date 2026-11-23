import { memo, useState } from "react";
import type { WireImage } from "../../protocol/types";
import { fmtBytes, fmtSeconds, fmtTokens, outputLines, toolStatus, type Tone } from "../../lib/format";
import { previewsFor } from "../../lib/previews";
import type { Entry, SubRun } from "../../state/transcript";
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

export const EntryView = memo(function EntryView({ entry }: { entry: Entry }) {
  switch (entry.kind) {
    case "user":
      return <UserMessage text={entry.text} images={entry.images} />;
    case "assistant":
      return (
        <div className={styles.assistant}>
          <Markdown text={entry.text} />
          {entry.streaming && <span className={styles.cursor} />}
        </div>
      );
    case "thinking":
      return <Thinking entry={entry} />;
    case "tool":
      return <ToolCard entry={entry} />;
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

function Thinking({ entry }: { entry: Extract<Entry, { kind: "thinking" }> }) {
  const [open, setOpen] = useState(false);
  const parts = ["思考"];
  if (entry.streaming) parts[0] = "思考中…";
  if (entry.durationMs) parts.push(fmtSeconds(entry.durationMs));
  if (entry.tokens) parts.push(`${fmtTokens(entry.tokens)} token`);
  else if (entry.est) parts.push(`约 ${fmtTokens(entry.est)} token`);
  const lines = entry.text.trimEnd().split("\n");
  return (
    <div className={styles.thinking}>
      <button type="button" className={styles.thinkHead} onClick={() => setOpen(!open)} disabled={entry.streaming}>
        {open ? "▾" : "▸"} {parts.join(" · ")}
      </button>
      {entry.streaming && <div className={styles.thinkBody}>{lines.slice(-4).join("\n")}</div>}
      {!entry.streaming && open && <div className={styles.thinkBody}>{entry.text}</div>}
    </div>
  );
}

function ToolCard({ entry }: { entry: Extract<Entry, { kind: "tool" }> }) {
  const [open, setOpen] = useState(false);
  const r = entry.result;
  let status: { label: string; detail: string; tone: Tone };
  if (entry.status === "running") status = { label: "运行中…", detail: "", tone: "faint" };
  else if (entry.status === "background") status = { label: "后台运行中…", detail: "", tone: "faint" };
  else status = r ? toolStatus(r) : { label: "", detail: "", tone: "faint" };
  const lines = r && entry.status === "done" ? outputLines(r) : [];
  const shown = open ? lines : lines.slice(0, previewMax);
  const foldable = entry.status !== "running";
  const command = entry.command.split(/\s+/).join(" ");
  return (
    <div className={styles.tool}>
      <button type="button" className={styles.toolHead} onClick={() => foldable && setOpen(!open)} title={entry.command}>
        <span className={styles.toolName}>{entry.name}</span>
        <span className={styles.toolArgs}>({open ? entry.command : command})</span>
      </button>
      <div className={styles.toolStatus}>
        └ <span className={toneClass[status.tone]}>{status.label}</span>
        {status.detail && <span className={styles.faint}> · {status.detail}</span>}
      </div>
      {entry.sub && <Subagent sub={entry.sub} open={open} />}
      {shown.length > 0 && <pre className={styles.output}>{shown.join("\n")}</pre>}
      {lines.length > shown.length && (
        <button type="button" className={styles.more} onClick={() => setOpen(true)}>
          … 还有 {lines.length - shown.length} 行，点击展开
        </button>
      )}
    </div>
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
